package health

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestRetryBudgetFloorAllowsFewRetriesAtStart(t *testing.T) {
	b := NewRetryBudget(0.2, 100, 10)

	first, second := b.TryRetry(), b.TryRetry()
	if !first || !second {
		t.Fatal("в начале работы два повтора (20% от базы 10) должны пройти")
	}
	if b.TryRetry() {
		t.Fatal("третий повтор превышает 20% базы")
	}
}

func TestRetryBudgetGrowsWithFlow(t *testing.T) {
	b := NewRetryBudget(0.2, 100, 10)
	for range 80 {
		b.RecordFirst()
	}
	allowed := 0
	for b.TryRetry() {
		allowed++
		if allowed > 100 {
			t.Fatal("бюджет не ограничивает повторы")
		}
	}
	// 80 первых попыток: повторы могут занять до 20% окна, то есть 20 из 100
	if allowed < 19 || allowed > 21 {
		t.Fatalf("разрешено %d повторов, ожидалось около 20", allowed)
	}
}

// Все платежи заканчиваются ошибкой канала и просят по два повтора: бюджет
// должен удержать долю повторов в пределах пятой части всех попыток.
func TestRetryBudgetCapsRetryShareUnderTotalFailure(t *testing.T) {
	b := NewRetryBudget(0.2, 100, 10)
	const payments = 1000
	retries := 0
	for range payments {
		b.RecordFirst()
		for range 2 {
			if !b.TryRetry() {
				break
			}
			retries++
		}
	}
	share := float64(retries) / float64(payments+retries)
	if share > 0.2+2.0/float64(payments) {
		t.Fatalf("повторов %d из %d попыток (%.1f%%), больше 20%%", retries, payments+retries, share*100)
	}
	if retries < 200 {
		t.Fatalf("повторов всего %d: бюджет не должен быть заметно строже 20%%", retries)
	}
}

func TestRetryBudgetRecoversWhenFlowIsHealthy(t *testing.T) {
	b := NewRetryBudget(0.2, 50, 10)
	for range 50 {
		b.RecordFirst()
		b.TryRetry()
	}
	if b.TryRetry() {
		t.Fatal("бюджет должен быть исчерпан")
	}
	for range 50 { // поток без ошибок вытесняет старые повторы из окна
		b.RecordFirst()
	}
	if !b.TryRetry() {
		t.Fatal("после здорового потока повторы снова должны быть доступны")
	}
}

func TestRetryBudgetDenialTakesNothing(t *testing.T) {
	b := NewRetryBudget(0.2, 100, 10)
	b.TryRetry()
	b.TryRetry()
	for range 50 {
		if b.TryRetry() {
			t.Fatal("отказанные повторы не должны расходовать окно")
		}
	}
	for range 40 { // 40 первых попыток дают место ещё на 8 повторов, а не меньше
		b.RecordFirst()
	}
	got := 0
	for b.TryRetry() {
		got++
	}
	if got < 7 || got > 9 {
		t.Fatalf("после 40 первых попыток разрешено %d повторов, ожидалось около 8", got)
	}
}

func TestRetryBudgetDefaults(t *testing.T) {
	b := NewRetryBudget(0, 0, 0)
	if b.ratio != DefaultRetryRatio || len(b.ring) != DefaultRetryWindow || b.floor != DefaultRetryFloor {
		t.Fatalf("%+v", b)
	}
}

func TestRetryBudgetConcurrent(t *testing.T) {
	b := NewRetryBudget(0.2, 100, 10)
	var wg sync.WaitGroup
	var firsts, retries atomic.Int64
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				b.RecordFirst()
				firsts.Add(1)
				if b.TryRetry() {
					retries.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	total := firsts.Load() + retries.Load()
	if float64(retries.Load()) > 0.2*float64(total)+3 {
		t.Fatalf("повторов %d из %d попыток", retries.Load(), total)
	}
}

func TestRetryBudgetAccountsForEvictedRetry(t *testing.T) {
	b := NewRetryBudget(0.2, 5, 5)
	if !b.TryRetry() {
		t.Fatal("начальный повтор должен пройти")
	}
	for range 4 {
		b.RecordFirst()
	}
	finish := b.ReserveRetry()
	if finish == nil {
		t.Fatal("старый повтор выходит из окна, новый должен пройти")
	}
	finish(true)
	if b.filled != 5 || b.retries != 1 || b.TryRetry() {
		t.Fatal("в окне должен остаться один повтор")
	}
}

func TestPendingRetryDoesNotEnterWindowUntilDispatch(t *testing.T) {
	b := NewRetryBudget(0.2, 10, 5)
	cancelled := b.ReserveRetry()
	if cancelled == nil || b.ReserveRetry() != nil {
		t.Fatal("резерв должен занять единственное свободное место")
	}
	cancelled(false)
	cancelled(true)
	if b.filled != 0 || b.retries != 0 {
		t.Fatal("отмена не должна менять окно")
	}
	dispatched := b.ReserveRetry()
	if dispatched == nil {
		t.Fatal("отмена должна вернуть место")
	}
	dispatched(true)
	dispatched(false)
	if b.filled != 1 || b.retries != 1 || b.pending != 0 {
		t.Fatal("отправленный повтор должен попасть в окно ровно один раз")
	}
}
