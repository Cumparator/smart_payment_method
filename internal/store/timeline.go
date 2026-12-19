package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// pgInvalidText — id не похож на UUID; такого платежа быть не может.
const pgInvalidText = "22P02"

// PaymentEvent is one row of payment_events: a state change of the payment.
type PaymentEvent struct {
	From   string
	To     payment.State
	Reason string
	At     time.Time
}

// DecisionRecord is one row of routing_decisions: the router's choice for an attempt.
type DecisionRecord struct {
	AttemptNo int
	Strategy  string
	Decision  json.RawMessage
	At        time.Time
}

// PaymentTimeline is everything recorded about a payment, each part in time order.
type PaymentTimeline struct {
	Payment   payment.Payment
	Events    []PaymentEvent
	Attempts  []payment.Attempt
	Decisions []DecisionRecord
}

// GetPaymentTimeline loads a payment with its state changes, attempts, and
// routing decisions from one snapshot. ErrPaymentNotFound if there is no such payment.
func (d *DB) GetPaymentTimeline(ctx context.Context, id string) (PaymentTimeline, error) {
	var tl PaymentTimeline
	err := pgx.BeginTxFunc(ctx, d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var row PaymentRow
		err := tx.QueryRow(ctx, `
			SELECT id, idempotency_key, amount, currency, state, attempts_count, next_run_at, created_at, updated_at
			FROM payments WHERE id = $1`, id).Scan(
			&row.ID, &row.IdempotencyKey, &row.Amount, &row.Currency, &row.State, &row.AttemptsCount, &row.NextRunAt, &row.CreatedAt, &row.UpdatedAt)
		var pgErr *pgconn.PgError
		if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pgErr) && pgErr.Code == pgInvalidText {
			return ErrPaymentNotFound
		}
		if err != nil {
			return fmt.Errorf("get payment: %w", err)
		}
		tl.Payment = toPayment(row)

		if tl.Events, err = paymentEvents(ctx, tx, id); err != nil {
			return err
		}
		if tl.Attempts, err = paymentAttempts(ctx, tx, id); err != nil {
			return err
		}
		tl.Decisions, err = routingDecisions(ctx, tx, id)
		return err
	})
	if err != nil {
		return PaymentTimeline{}, err
	}
	return tl, nil
}

func paymentEvents(ctx context.Context, tx pgx.Tx, id string) ([]PaymentEvent, error) {
	rows, err := tx.Query(ctx, `
		SELECT COALESCE(from_state, ''), to_state, COALESCE(reason, ''), at
		FROM payment_events WHERE payment_id = $1 ORDER BY at, id`, id)
	if err != nil {
		return nil, fmt.Errorf("list payment events: %w", err)
	}
	out := make([]PaymentEvent, 0)
	for rows.Next() {
		var e PaymentEvent
		var to string
		if err := rows.Scan(&e.From, &to, &e.Reason, &e.At); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan payment event: %w", err)
		}
		e.To = payment.State(to)
		out = append(out, e)
	}
	return out, rows.Err()
}

func paymentAttempts(ctx context.Context, tx pgx.Tx, id string) ([]payment.Attempt, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+attemptColumns+` FROM attempts WHERE payment_id = $1 ORDER BY attempt_no`, id)
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	out := make([]payment.Attempt, 0)
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan attempt: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func routingDecisions(ctx context.Context, tx pgx.Tx, id string) ([]DecisionRecord, error) {
	rows, err := tx.Query(ctx, `
		SELECT attempt_no, strategy, decision, at
		FROM routing_decisions WHERE payment_id = $1 ORDER BY at, id`, id)
	if err != nil {
		return nil, fmt.Errorf("list routing decisions: %w", err)
	}
	out := make([]DecisionRecord, 0)
	for rows.Next() {
		var r DecisionRecord
		if err := rows.Scan(&r.AttemptNo, &r.Strategy, &r.Decision, &r.At); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan routing decision: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
