package resilience

import (
	"sync"
	"time"
)

type cbState int

const (
	stateClosed cbState = iota
	stateOpen
	stateHalfOpen
)

type modelCircuit struct {
	state            cbState
	consecutiveFail  int
	openedAt         time.Time
	halfOpenInFlight bool
}

// CircuitBreaker tracks per-model health with Closed -> Open -> HalfOpen recovery.
type CircuitBreaker struct {
	mu               sync.Mutex
	failureThreshold int
	resetTimeout     time.Duration
	nowFunc          func() time.Time
	models           map[string]*modelCircuit
}

func NewCircuitBreaker(failureThreshold int, resetTimeout time.Duration) *CircuitBreaker {
	if failureThreshold <= 0 {
		failureThreshold = 5
	}
	if resetTimeout <= 0 {
		resetTimeout = 30 * time.Second
	}
	return &CircuitBreaker{
		failureThreshold: failureThreshold,
		resetTimeout:     resetTimeout,
		nowFunc:          time.Now,
		models:           make(map[string]*modelCircuit),
	}
}

func (cb *CircuitBreaker) Allow(model string) bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	mc := cb.getOrCreateLocked(model)
	switch mc.state {
	case stateClosed:
		return true
	case stateOpen:
		if cb.nowFunc().Sub(mc.openedAt) >= cb.resetTimeout {
			mc.state = stateHalfOpen
			mc.halfOpenInFlight = true
			return true
		}
		return false
	case stateHalfOpen:
		if !mc.halfOpenInFlight {
			mc.halfOpenInFlight = true
			return true
		}
		return false
	default:
		return true
	}
}

func (cb *CircuitBreaker) RecordSuccess(model string) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	mc := cb.getOrCreateLocked(model)
	mc.state = stateClosed
	mc.consecutiveFail = 0
	mc.halfOpenInFlight = false
}

func (cb *CircuitBreaker) RecordFailure(model string) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	mc := cb.getOrCreateLocked(model)
	if mc.state == stateHalfOpen {
		mc.state = stateOpen
		mc.openedAt = cb.nowFunc()
		mc.halfOpenInFlight = false
		return
	}
	mc.consecutiveFail++
	if mc.consecutiveFail >= cb.failureThreshold {
		mc.state = stateOpen
		mc.openedAt = cb.nowFunc()
	}
}

func (cb *CircuitBreaker) getOrCreateLocked(model string) *modelCircuit {
	mc, ok := cb.models[model]
	if !ok {
		mc = &modelCircuit{state: stateClosed}
		cb.models[model] = mc
	}
	return mc
}
