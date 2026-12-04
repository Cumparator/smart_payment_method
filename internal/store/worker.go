package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/jackc/pgx/v5"
)

// ErrStateChanged — платёж уже не в том состоянии, из которого его переводили.
var ErrStateChanged = errors.New("store: состояние платежа изменилось")

// RoutingDecision — решение маршрутизатора для строки routing_decisions.
type RoutingDecision struct {
	Strategy string
	Details  json.RawMessage // кандидаты, причины исключения, оценки
}

func (r RoutingDecision) detailsOrEmpty() json.RawMessage {
	if len(r.Details) == 0 {
		return json.RawMessage("{}")
	}
	return r.Details
}

// Completion — итог попытки и связанный с ним переход платежа.
type Completion struct {
	PaymentID string
	AttemptNo int
	AttemptTo payment.AttemptState // из STARTED
	PaymentTo payment.State        // из PROCESSING
	NextRunAt time.Time            // нулевое значение — next_run_at не меняется
	Reason    string
}

func nextRunArg(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// moveState — CAS-переход платежа с записью в payment_events. Вызывается внутри транзакции.
func moveState(ctx context.Context, tx pgx.Tx, id string, from, to payment.State, nextRunAt time.Time, reason string) (bool, error) {
	updatedAt, err := moveStateChecked(ctx, tx, id, from, to, nextRunAt, reason, time.Time{})
	return !updatedAt.IsZero(), err
}

func moveStateChecked(ctx context.Context, tx pgx.Tx, id string, from, to payment.State, nextRunAt time.Time, reason string, claimedAt time.Time) (time.Time, error) {
	var updatedAt time.Time
	err := tx.QueryRow(ctx, `
        UPDATE payments
        SET state = $1, next_run_at = COALESCE($4::timestamptz, next_run_at),
            updated_at = GREATEST(clock_timestamp(), updated_at + interval '1 microsecond')
        WHERE id = $2 AND state = $3
          AND ($5::timestamptz IS NULL OR updated_at = $5)
        RETURNING updated_at`,
		string(to), id, string(from), nextRunArg(nextRunAt), nextRunArg(claimedAt)).Scan(&updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	_, err = tx.Exec(ctx, `
        INSERT INTO payment_events (payment_id, from_state, to_state, reason)
        VALUES ($1, $2, $3, $4)`, id, string(from), string(to), reason)
	if err != nil {
		return time.Time{}, err
	}
	return updatedAt, nil
}

// ClaimPayment забирает один готовый к обработке платёж: RECEIVED с next_run_at <= now
// переводится в PROCESSING. SKIP LOCKED позволяет нескольким воркерам брать
// разные платежи, не мешая друг другу. Второго результата false — очередь пуста.
func (d *DB) ClaimPayment(ctx context.Context, now time.Time) (payment.Payment, bool, error) {
	return d.ClaimPaymentFor(ctx, now, 0)
}

// ClaimPaymentFor protects a claim while a worker prepares the channel attempt.
// The protection is replaced when the attempt starts.
func (d *DB) ClaimPaymentFor(ctx context.Context, now time.Time, protectedFor time.Duration) (payment.Payment, bool, error) {
	var out payment.Payment
	found := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		var row PaymentRow
		var dbNow time.Time
		err := tx.QueryRow(ctx, `
			SELECT id, idempotency_key, amount, currency, state, attempts_count, next_run_at, created_at, updated_at, clock_timestamp()
			FROM payments
			WHERE state = 'RECEIVED' AND next_run_at <= $1
			ORDER BY next_run_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED`, now).Scan(
			&row.ID, &row.IdempotencyKey, &row.Amount, &row.Currency, &row.State,
			&row.AttemptsCount, &row.NextRunAt, &row.CreatedAt, &row.UpdatedAt, &dbNow)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var protectedUntil time.Time
		if protectedFor > 0 {
			protectedUntil = dbNow.Add(protectedFor)
			row.NextRunAt = protectedUntil
		}
		claimedAt, err := moveStateChecked(ctx, tx, row.ID, payment.Received, payment.Processing, protectedUntil, "взят воркером", time.Time{})
		if err != nil {
			return err
		}
		if claimedAt.IsZero() {
			return ErrStateChanged
		}
		row.State = payment.Processing
		row.UpdatedAt = claimedAt
		out = toPayment(row)
		found = true
		return nil
	})
	if err != nil {
		return payment.Payment{}, false, err
	}
	return out, found, nil
}

// TransitionStatusAt — как TransitionStatus, но дополнительно задаёт next_run_at
// (нулевое время — не менять). Нужен для отложенного повтора и сверки.
func (d *DB) TransitionStatusAt(ctx context.Context, id string, from, to payment.State, nextRunAt time.Time, reason string) (bool, error) {
	if err := payment.ValidateTransition(from, to); err != nil {
		return false, err
	}
	var ok bool
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		var err error
		ok, err = moveState(ctx, tx, id, from, to, nextRunAt, reason)
		return err
	})
	return ok && err == nil, err
}

// TransitionClaimedPayment uses the claim returned by ClaimPayment. A worker
// whose claim was recovered cannot change a newly claimed payment.
func (d *DB) TransitionClaimedPayment(ctx context.Context, p payment.Payment, to payment.State, nextRunAt time.Time, reason string) (bool, error) {
	if p.UpdatedAt.IsZero() {
		return false, ErrStateChanged
	}
	if err := payment.ValidateTransition(payment.Processing, to); err != nil {
		return false, err
	}
	var changed bool
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		updatedAt, err := moveStateChecked(ctx, tx, p.ID, payment.Processing, to, nextRunAt, reason, p.UpdatedAt)
		changed = !updatedAt.IsZero()
		return err
	})
	return changed && err == nil, err
}

// CompleteAttempt в одной транзакции фиксирует исход попытки (STARTED → AttemptTo)
// и переводит платёж (PROCESSING → PaymentTo). Результат либо сохранён целиком,
// либо нет: платёж не останется в PROCESSING при уже завершённой попытке.
// false — попытку успел изменить кто-то другой (например, уборщик зависших);
// платёж при этом не трогается.
func (d *DB) CompleteAttempt(ctx context.Context, c Completion) (bool, error) {
	if err := payment.ValidateAttemptTransition(payment.AttemptStarted, c.AttemptTo); err != nil {
		return false, err
	}
	if err := payment.ValidateTransition(payment.Processing, c.PaymentTo); err != nil {
		return false, err
	}
	done := false
	err := d.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE attempts
			SET state = $1,
			    finished_at = CASE WHEN $1::text IN ('STARTED', 'UNKNOWN') THEN NULL ELSE now() END
			WHERE payment_id = $2 AND attempt_no = $3 AND state = 'STARTED'`,
			string(c.AttemptTo), c.PaymentID, c.AttemptNo)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		ok, err := moveState(ctx, tx, c.PaymentID, payment.Processing, c.PaymentTo, c.NextRunAt, c.Reason)
		if err != nil {
			return err
		}
		if !ok {
			return ErrStateChanged // откатит и обновление попытки
		}
		done = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return done, nil
}
