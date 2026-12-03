package health

import "sync"

// Значения по умолчанию для бюджета повторов.
const (
	DefaultRetryRatio  = 0.2 // повторы — не больше пятой части попыток
	DefaultRetryWindow = 100 // сколько последних попыток смотрим
	DefaultRetryFloor  = 10  // база для доли, пока попыток в окне мало
)

// RetryBudget — общий для всех каналов лимит повторных попыток. Когда каналы
// массово ошибаются, повторы каждого платежа удвоили бы нагрузку на и без того
// больные каналы; бюджет не даёт повторам занять больше ratio от последних
// попыток. Если при запуске повтора места в бюджете нет, платёж завершается неудачей.
//
// В окне хранятся последние window попыток: первые и повторные. Повтор
// разрешён, если после него доля повторов в окне не превысит ratio. Пока попыток
// меньше floor, доля считается от floor: в начале работы можно сделать
// несколько повторов, а не ни одного.
type RetryBudget struct {
	ratio float64
	floor int

	mu      sync.Mutex
	ring    []bool // true — повтор
	head    int
	filled  int
	retries int
	pending int
}

// NewRetryBudget создаёт бюджет; нулевые и отрицательные параметры заменяются
// значениями по умолчанию.
func NewRetryBudget(ratio float64, window, floor int) *RetryBudget {
	if ratio <= 0 {
		ratio = DefaultRetryRatio
	}
	if window <= 0 {
		window = DefaultRetryWindow
	}
	if floor <= 0 {
		floor = DefaultRetryFloor
	}
	return &RetryBudget{ratio: ratio, floor: floor, ring: make([]bool, window)}
}

// RecordFirst учитывает первую попытку платежа.
func (b *RetryBudget) RecordFirst() {
	b.mu.Lock()
	b.pushLocked(false)
	b.mu.Unlock()
}

// TryRetry records a retry immediately, if the budget allows it.
func (b *RetryBudget) TryRetry() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.canReserveLocked() {
		return false
	}
	b.pushLocked(true)
	return true
}

// ReserveRetry reserves capacity while a worker prepares a retry. The returned
// function records the retry immediately before dispatch, or releases the
// reservation if preparation fails. Subsequent calls do nothing.
func (b *RetryBudget) ReserveRetry() (finish func(dispatched bool)) {
	b.mu.Lock()
	if !b.canReserveLocked() {
		b.mu.Unlock()
		return nil
	}
	b.pending++
	b.mu.Unlock()

	done := false
	return func(dispatched bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if done {
			return
		}
		done = true
		b.pending--
		if dispatched {
			b.pushLocked(true)
		}
	}
}

func (b *RetryBudget) canReserveLocked() bool {
	incoming := b.pending + 1
	if incoming > len(b.ring) {
		return false
	}
	filled := min(b.filled+incoming, len(b.ring))
	retries := b.retries + incoming
	// Include the retries that would leave the window as pending retries arrive.
	evicted := b.filled + incoming - filled
	oldest := (b.head + len(b.ring) - b.filled) % len(b.ring)
	for i := range evicted {
		if b.ring[(oldest+i)%len(b.ring)] {
			retries--
		}
	}
	return float64(retries) <= b.ratio*float64(max(filled, b.floor))+1e-9
}

func (b *RetryBudget) pushLocked(retry bool) {
	if b.filled == len(b.ring) {
		if b.ring[b.head] {
			b.retries--
		}
	} else {
		b.filled++
	}
	b.ring[b.head] = retry
	b.head = (b.head + 1) % len(b.ring)
	if retry {
		b.retries++
	}
}
