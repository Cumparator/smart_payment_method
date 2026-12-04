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

type ReconciliationClaim struct {
	Payment payment.Payment
	Attempt payment.Attempt
}

// ClaimReconciliation reserves one due payment until the current check can
// finish. A crashed checker leaves a claim that becomes due again.
func (d *DB) ClaimReconciliation(ctx context.Context, now time.Time, lease time.Duration) (ReconciliationClaim, bool, error) {
	var claim ReconciliationClaim
	found := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		var row PaymentRow
		err := tx.QueryRow(ctx, `
            WITH candidate AS (
                SELECT id FROM payments
                WHERE state = 'RECONCILING' AND next_run_at <= $1
                ORDER BY next_run_at, id
                LIMIT 1 FOR UPDATE SKIP LOCKED
            )
            UPDATE payments p
            SET next_run_at = clock_timestamp() + $2::bigint * interval '1 microsecond',
                updated_at = GREATEST(clock_timestamp(), p.updated_at + interval '1 microsecond')
            FROM candidate c WHERE p.id = c.id
            RETURNING p.id, p.idempotency_key, p.amount, p.currency, p.state, p.attempts_count,
                      p.next_run_at, p.created_at, p.updated_at`, now, lease.Microseconds()).Scan(
			&row.ID, &row.IdempotencyKey, &row.Amount, &row.Currency, &row.State, &row.AttemptsCount,
			&row.NextRunAt, &row.CreatedAt, &row.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}

		attempt, err := scanAttempt(tx.QueryRow(ctx, "SELECT "+attemptColumns+`
            FROM attempts WHERE payment_id = $1 AND state IN ('STARTED', 'UNKNOWN')`, row.ID))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		claim = ReconciliationClaim{Payment: toPayment(row), Attempt: attempt}
		found = true
		return nil
	})
	return claim, found && err == nil, err
}

// FinishReconciliation commits the attempt result, payment and event together.
// An expired and replaced claim cannot change the payment or its attempt.
func (d *DB) FinishReconciliation(ctx context.Context, claim ReconciliationClaim, attemptTo payment.AttemptState, paymentTo payment.State, nextRunAt time.Time, reason string) (bool, error) {
	if err := payment.ValidateTransition(payment.Reconciling, paymentTo); err != nil {
		return false, err
	}
	if attemptTo != "" {
		if err := payment.ValidateAttemptTransition(claim.Attempt.State, attemptTo); err != nil {
			return false, err
		}
	}
	changed := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		if attemptTo != "" {
			tag, err := tx.Exec(ctx, `
                UPDATE attempts SET state = $1, finished_at = clock_timestamp()
                WHERE payment_id = $2 AND attempt_no = $3 AND state = $4`,
				attemptTo, claim.Payment.ID, claim.Attempt.AttemptNo, claim.Attempt.State)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return ErrStateChanged
			}
		}
		updatedAt, err := moveStateChecked(ctx, tx, claim.Payment.ID, payment.Reconciling, paymentTo, nextRunAt, reason, claim.Payment.UpdatedAt)
		if err != nil {
			return err
		}
		if updatedAt.IsZero() {
			return ErrStateChanged
		}
		changed = true
		return nil
	})
	if errors.Is(err, ErrStateChanged) {
		return false, nil
	}
	return changed && err == nil, err
}
