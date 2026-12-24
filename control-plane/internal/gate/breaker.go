package gate

import (
	"sync"
	"time"
)

type BreakerState string

const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half_open"
)

// Breaker — circuit breaker: failureThreshold последовательных ошибок → open
// на cooldown; затем half-open пропускает один пробный запрос; successThreshold
// успехов подряд → closed/healthy; ошибка в half-open снова открывает.
type Breaker struct {
	mu               sync.Mutex
	state            BreakerState
	failures         int
	halfSuccesses    int
	openedAt         time.Time
	probeInFlight    bool
	failureThreshold int
	successThreshold int
	cooldown         time.Duration
	now              func() time.Time
}

func NewBreaker(failureThreshold, successThreshold int, cooldown time.Duration, clock func() time.Time) *Breaker {
	if failureThreshold <= 0 {
		failureThreshold = 3
	}
	if successThreshold <= 0 {
		successThreshold = 2
	}
	if clock == nil {
		clock = time.Now
	}
	return &Breaker{state: BreakerClosed, failureThreshold: failureThreshold, successThreshold: successThreshold, cooldown: cooldown, now: clock}
}

// Allow проверяет, можно ли выполнить запрос. В half-open разрешён только
// один одновременный пробный запрос.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	switch b.state {
	case BreakerClosed:
		return true
	case BreakerOpen:
		if now.Sub(b.openedAt) >= b.cooldown {
			b.state = BreakerHalfOpen
			b.halfSuccesses = 0
			b.probeInFlight = true
			return true
		}
		return false
	case BreakerHalfOpen:
		if b.probeInFlight {
			return false
		}
		b.probeInFlight = true
		return true
	}
	return false
}

func (b *Breaker) Record(success bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if success {
		switch b.state {
		case BreakerClosed:
			b.failures = 0
		case BreakerHalfOpen:
			b.probeInFlight = false
			b.halfSuccesses++
			if b.halfSuccesses >= b.successThreshold {
				b.state = BreakerClosed
				b.failures = 0
				b.halfSuccesses = 0
			}
		case BreakerOpen:
			// поздний успех отменённого запроса не закрывает открытый breaker
		}
		return
	}
	switch b.state {
	case BreakerClosed:
		b.failures++
		if b.failures >= b.failureThreshold {
			b.state = BreakerOpen
			b.openedAt = now
			b.probeInFlight = false
		}
	case BreakerHalfOpen:
		b.probeInFlight = false
		b.state = BreakerOpen
		b.openedAt = now
		b.halfSuccesses = 0
	case BreakerOpen:
		b.openedAt = now
	}
}

// ForceOpen немедленно открывает breaker (например, при смене host key).
func (b *Breaker) ForceOpen() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = BreakerOpen
	b.openedAt = b.now()
	b.failures = b.failureThreshold
	b.halfSuccesses = 0
	b.probeInFlight = false
}

func (b *Breaker) State() BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}
