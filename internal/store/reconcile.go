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
			ORDER BY a.started_at, a.payment_id, a.attempt_no
			LIMIT $3
			FOR UPDATE OF a SKIP LOCKED`, staleBefore, string(payment.Processing), limit)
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
			// Lock the payment after the attempt, matching CompleteAttempt's lock
			// order and avoiding a race with a worker finishing the channel call.
			var state payment.State
			err := tx.QueryRow(ctx, `SELECT state FROM payments WHERE id = $1 FOR UPDATE`, candidate.paymentID).Scan(&state)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if state != payment.Processing {
				continue
			}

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
