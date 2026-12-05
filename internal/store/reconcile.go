package store

import (
	"context"
	"errors"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/jackc/pgx/v5"
)

const staleAttemptReason = "попытка зависла после перезапуска; требуется сверка"

type staleAttempt struct {
	paymentID string
	attemptNo int
}

// ReconciliationJob is an UNKNOWN attempt claimed for status lookup. The
// payment's UpdatedAt is a fencing token: a stale reconciler cannot finish a
// job reclaimed by another instance.
type ReconciliationJob struct {
	Payment payment.Payment
	Attempt payment.Attempt
}

// ClaimReconciliation reserves one due reconciliation job for lease. A short
// database transaction and SKIP LOCKED let several reconcilers share the queue.
func (d *DB) ClaimReconciliation(ctx context.Context, lease time.Duration) (ReconciliationJob, bool, error) {
	if lease <= 0 {
		lease = 30 * time.Second
	}
	var job ReconciliationJob
	found := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		var p payment.Payment
		var a payment.Attempt
		err := tx.QueryRow(ctx, `
			SELECT p.id, p.idempotency_key, p.amount, p.currency, p.state,
			       p.attempts_count, p.next_run_at, p.created_at, p.updated_at,
			       a.payment_id, a.attempt_no, a.channel_id, a.state, a.started_at, a.finished_at
			FROM payments p
		JOIN attempts a ON a.payment_id = p.id
		WHERE p.state = $1 AND p.next_run_at <= clock_timestamp() AND a.state = $2
		ORDER BY p.next_run_at, p.id, a.attempt_no
		LIMIT 1
		FOR UPDATE OF p, a SKIP LOCKED`,
			string(payment.Reconciling), string(payment.AttemptUnknown)).Scan(
			&p.ID, &p.IdempotencyKey, &p.Amount, &p.Currency, &p.State,
			&p.AttemptsCount, &p.NextRunAt, &p.CreatedAt, &p.UpdatedAt,
			&a.PaymentID, &a.AttemptNo, &a.ChannelID, &a.State, &a.StartedAt, &a.FinishedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}

		var nextRunAt time.Time
		err = tx.QueryRow(ctx, `
			UPDATE payments
			SET next_run_at = clock_timestamp() + $2::bigint * interval '1 microsecond',
			    updated_at = GREATEST(clock_timestamp(), updated_at + interval '1 microsecond')
			WHERE id = $1 AND state = $3
			RETURNING updated_at, next_run_at`,
			p.ID, lease.Microseconds(), string(payment.Reconciling)).Scan(&p.UpdatedAt, &nextRunAt)
		if err != nil {
			return err
		}
		p.NextRunAt = nextRunAt
		job = ReconciliationJob{Payment: p, Attempt: a}
		found = true
		return nil
	})
	if err != nil {
		return ReconciliationJob{}, false, err
	}
	return job, found, nil
}

// ResolveReconciliation atomically updates an UNKNOWN attempt (when attemptTo
// is non-empty) and its RECONCILING payment. An empty attemptTo leaves the
// attempt UNKNOWN for manual review.
func (d *DB) ResolveReconciliation(ctx context.Context, job ReconciliationJob, attemptTo payment.AttemptState, paymentTo payment.State, nextRunAt time.Time, reason string) (bool, error) {
	if attemptTo != "" {
		if err := payment.ValidateAttemptTransition(payment.AttemptUnknown, attemptTo); err != nil {
			return false, err
		}
	}
	if err := payment.ValidateTransition(payment.Reconciling, paymentTo); err != nil {
		return false, err
	}
	resolved := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		if attemptTo != "" {
			tag, err := tx.Exec(ctx, `
				UPDATE attempts
				SET state = $1, finished_at = now()
				WHERE payment_id = $2 AND attempt_no = $3 AND state = $4`,
				string(attemptTo), job.Attempt.PaymentID, job.Attempt.AttemptNo, string(payment.AttemptUnknown))
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
		}

		updatedAt, err := moveStateChecked(ctx, tx, job.Payment.ID, payment.Reconciling, paymentTo,
			nextRunAt, reason, job.Payment.UpdatedAt)
		if err != nil {
			return err
		}
		if updatedAt.IsZero() {
			if attemptTo != "" {
				return ErrStateChanged // roll back the attempt transition too
			}
			return nil
		}
		resolved = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return resolved, nil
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
