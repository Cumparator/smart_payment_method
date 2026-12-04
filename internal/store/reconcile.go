package store

import (
	"context"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/jackc/pgx/v5"
)

const staleAttemptReason = "попытка зависла после перезапуска; требуется сверка"

type staleAttempt struct {
	paymentID string
	attemptNo int
}

// MoveStaleAttemptsToReconciliation marks old STARTED attempts UNKNOWN and
// makes their payments immediately available to the reconciler. Each attempt
// and payment transition is committed together with the payment event.
func (d *DB) MoveStaleAttemptsToReconciliation(ctx context.Context, staleBefore, nextRunAt time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}

	moved := 0
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT a.payment_id, a.attempt_no
			FROM attempts a
			JOIN payments p ON p.id = a.payment_id
			WHERE a.state = 'STARTED'
			  AND a.started_at <= $1
			  AND p.state = $2
			  AND p.next_run_at <= clock_timestamp()
			ORDER BY a.started_at, a.payment_id, a.attempt_no
			LIMIT $3
			FOR UPDATE OF a, p SKIP LOCKED`, staleBefore, string(payment.Processing), limit)
		if err != nil {
			return err
		}

		candidates := make([]staleAttempt, 0, limit)
		for rows.Next() {
			var candidate staleAttempt
			if err := rows.Scan(&candidate.paymentID, &candidate.attemptNo); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, candidate)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, candidate := range candidates {
			tag, err := tx.Exec(ctx, `
				UPDATE attempts
				SET state = 'UNKNOWN', finished_at = NULL
				WHERE payment_id = $1 AND attempt_no = $2
				  AND state = 'STARTED' AND started_at <= $3`,
				candidate.paymentID, candidate.attemptNo, staleBefore)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}

			ok, err := moveState(ctx, tx, candidate.paymentID, payment.Processing, payment.Reconciling,
				nextRunAt, staleAttemptReason)
			if err != nil {
				return err
			}
			if !ok {
				return ErrStateChanged
			}
			moved++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return moved, nil
}

// RequeueStaleClaims recovers payments abandoned before a worker wrote a live
// attempt. A prior technical error or confirmed cancellation can be retried.
func (d *DB) RequeueStaleClaims(ctx context.Context, staleBefore, nextRunAt time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	const unresolvedAttempt = `
        SELECT 1 FROM attempts a
        WHERE a.payment_id = p.id AND a.state NOT IN ('CHANNEL_ERROR', 'CANCELLED')`

	requeued := 0
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
            SELECT p.id
            FROM payments p
            WHERE p.state = 'PROCESSING'
              AND p.updated_at <= $1
              AND p.next_run_at <= clock_timestamp()
              AND NOT EXISTS (`+unresolvedAttempt+`)
            ORDER BY p.updated_at, p.id
            LIMIT $2
            FOR UPDATE OF p SKIP LOCKED`, staleBefore, limit)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}

		for _, id := range ids {
			// Recheck with the payment locked and a fresh snapshot. An attempt
			// might have been committed while the candidate query was starting.
			var safe bool
			err := tx.QueryRow(ctx, `
                SELECT NOT EXISTS (`+unresolvedAttempt+`) FROM payments p WHERE p.id = $1`, id).Scan(&safe)
			if err != nil {
				return err
			}
			if !safe {
				continue
			}
			ok, err := moveState(ctx, tx, id, payment.Processing, payment.Received,
				nextRunAt, "захват платежа истёк до начала попытки")
			if err != nil {
				return err
			}
			if !ok {
				return ErrStateChanged
			}
			requeued++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return requeued, nil
}
