package plugin

import (
	"testing"
	"time"
)

const (
	testThreshold = 3
	testOpenFor   = 30 * time.Second
)

type breakerFixture struct {
	b       *breaker
	now     time.Time
	changes []bool
	probe   admission
}

func newBreakerFixture() *breakerFixture {
	f := &breakerFixture{now: time.Unix(0, 0)}
	f.b = newBreaker(testThreshold, testOpenFor, func() time.Time { return f.now }, func(open bool) { f.changes = append(f.changes, open) })
	return f
}

func (f *breakerFixture) fail(n int) {
	for range n {
		f.b.record(admission{}, verdictFailure)
	}
}

// Each setup drives a fresh breaker into one of its states and clears the recorded changes.
func breakerStates() map[string]func(*breakerFixture) {
	return map[string]func(*breakerFixture){
		"closed": func(*breakerFixture) {},
		"closed one failure from opening": func(f *breakerFixture) {
			f.fail(testThreshold - 1)
		},
		"open": func(f *breakerFixture) {
			f.fail(testThreshold)
		},
		"open and expired": func(f *breakerFixture) {
			f.fail(testThreshold)
			f.now = f.now.Add(testOpenFor)
		},
		"half-open probing": func(f *breakerFixture) {
			f.fail(testThreshold)
			f.now = f.now.Add(testOpenFor)
			adm, ok := f.b.acquire()
			if !ok || !adm.probe {
				panic("setup: expected a probe admission")
			}
			f.probe = adm
		},
	}
}

func TestBreakerTransitions(t *testing.T) {
	type event struct {
		name  string
		apply func(*breakerFixture) (admitted, probe bool)
	}
	record := func(probe bool, v verdict) func(*breakerFixture) (bool, bool) {
		return func(f *breakerFixture) (bool, bool) {
			adm := admission{}
			if probe {
				adm = f.probe
			}
			f.b.record(adm, v)
			return false, false
		}
	}
	events := []event{
		{"acquire", func(f *breakerFixture) (bool, bool) { adm, ok := f.b.acquire(); return ok, adm.probe }},
		{"success", record(false, verdictSuccess)},
		{"failure", record(false, verdictFailure)},
		{"neutral", record(false, verdictNeutral)},
		{"probe success", record(true, verdictSuccess)},
		{"probe failure", record(true, verdictFailure)},
		{"probe neutral", record(true, verdictNeutral)},
	}
	type want struct {
		state    breakerState
		failures int
		probing  bool
		admitted bool
		probe    bool
		changes  []bool
	}
	closed := func(failures int) want { return want{state: breakerClosed, failures: failures} }
	open := want{state: breakerOpen, failures: testThreshold}
	halfOpen := want{state: breakerHalfOpen, failures: testThreshold, probing: true}
	// Every state × event pair; probe results only arrive while a probe is in flight.
	table := map[string]map[string]want{
		"closed": {
			"acquire": {state: breakerClosed, admitted: true},
			"success": closed(0),
			"failure": closed(1),
			"neutral": closed(0),
		},
		"closed one failure from opening": {
			"acquire": {state: breakerClosed, failures: testThreshold - 1, admitted: true},
			"success": closed(0),
			"failure": {state: breakerOpen, failures: testThreshold, changes: []bool{true}},
			"neutral": closed(testThreshold - 1),
		},
		"open": {
			"acquire": open,
			"success": open,
			"failure": open,
			"neutral": open,
		},
		"open and expired": {
			"acquire": {state: breakerHalfOpen, failures: testThreshold, probing: true, admitted: true, probe: true},
			"success": open,
			"failure": open,
			"neutral": open,
		},
		"half-open probing": {
			"acquire":       halfOpen,
			"success":       halfOpen,
			"failure":       halfOpen,
			"neutral":       halfOpen,
			"probe success": {state: breakerClosed, changes: []bool{false}},
			"probe failure": open,
			"probe neutral": {state: breakerHalfOpen, failures: testThreshold},
		},
	}
	for stateName, setup := range breakerStates() {
		for _, ev := range events {
			w, ok := table[stateName][ev.name]
			if !ok {
				continue
			}
			t.Run(stateName+"/"+ev.name, func(t *testing.T) {
				f := newBreakerFixture()
				setup(f)
				f.changes = nil
				admitted, probe := ev.apply(f)
				got := want{state: f.b.state, failures: f.b.failures, probing: f.b.probing, admitted: admitted, probe: probe, changes: f.changes}
				if got.state != w.state || got.failures != w.failures || got.probing != w.probing || got.admitted != w.admitted || got.probe != w.probe || len(got.changes) != len(w.changes) {
					t.Fatalf("got %+v, want %+v", got, w)
				}
				for i := range w.changes {
					if got.changes[i] != w.changes[i] {
						t.Fatalf("changes = %v, want %v", got.changes, w.changes)
					}
				}
			})
		}
	}
	for stateName := range table {
		if _, ok := breakerStates()[stateName]; !ok {
			t.Errorf("table state %q has no setup", stateName)
		}
	}
}

// A failed probe restarts the open period from the probe's failure.
func TestBreakerReopensForAFullPeriodAfterAFailedProbe(t *testing.T) {
	f := newBreakerFixture()
	f.fail(testThreshold)
	f.now = f.now.Add(testOpenFor)
	adm, ok := f.b.acquire()
	if !ok || !adm.probe {
		t.Fatal("no probe after the open period")
	}
	f.now = f.now.Add(time.Second)
	f.b.record(adm, verdictFailure)
	f.now = f.now.Add(testOpenFor - time.Nanosecond)
	if _, ok := f.b.acquire(); ok {
		t.Fatal("admitted a call before the renewed open period ended")
	}
	f.now = f.now.Add(time.Nanosecond)
	if adm, ok := f.b.acquire(); !ok || !adm.probe {
		t.Fatal("no probe after the renewed open period")
	}
}
