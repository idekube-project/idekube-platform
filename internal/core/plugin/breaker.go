package plugin

import (
	"sync"
	"time"
)

type breakerState int

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

type verdict int

const (
	// verdictNeutral says nothing about the plugin's health, such as a call the caller canceled.
	verdictNeutral verdict = iota
	verdictSuccess
	verdictFailure
)

// admission is the breaker's permission for one call; a probe is the single call let through while half-open.
type admission struct {
	probe bool
}

// breaker opens after threshold consecutive failures, rejects calls for openFor, then lets one probe through: a
// successful probe closes it and a failed one reopens it.
type breaker struct {
	threshold int
	openFor   time.Duration
	now       func() time.Time
	onChange  func(open bool)

	mu       sync.Mutex
	state    breakerState
	failures int
	openedAt time.Time
	probing  bool
}

func newBreaker(threshold int, openFor time.Duration, now func() time.Time, onChange func(open bool)) *breaker {
	return &breaker{threshold: threshold, openFor: openFor, now: now, onChange: onChange}
}

func (b *breaker) acquire() (admission, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case breakerClosed:
		return admission{}, true
	case breakerOpen:
		if b.now().Sub(b.openedAt) < b.openFor {
			return admission{}, false
		}
		b.state = breakerHalfOpen
	}
	if b.probing {
		return admission{}, false
	}
	b.probing = true
	return admission{probe: true}, true
}

func (b *breaker) record(adm admission, v verdict) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if adm.probe {
		b.probing = false
		switch v {
		case verdictSuccess:
			b.close()
		case verdictFailure:
			b.open()
		}
		return
	}
	// Results of calls admitted before the breaker opened do not move an open or half-open breaker.
	if b.state != breakerClosed {
		return
	}
	switch v {
	case verdictSuccess:
		b.failures = 0
	case verdictFailure:
		b.failures++
		if b.failures >= b.threshold {
			b.open()
		}
	}
}

func (b *breaker) open() {
	wasClosed := b.state == breakerClosed
	b.state = breakerOpen
	b.openedAt = b.now()
	if wasClosed {
		b.onChange(true)
	}
}

func (b *breaker) close() {
	b.state = breakerClosed
	b.failures = 0
	b.onChange(false)
}
