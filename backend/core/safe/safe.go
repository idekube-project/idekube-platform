// Package safe confines a panic to the unit of work it happened in: a
// request, a job's attempt, a reconciled row, a frame of a link. The unit
// fails with an error that carries the stack; the process goes on.
package safe

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/prometheus/client_golang/prometheus"
)

// Panics counts recovered panics by where they happened. Every registry of
// the process may register it.
var Panics = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "idekube_panics_total", Help: "Panics recovered, by where they happened",
}, []string{"where"})

// Panic is a recovered panic. It is permanent: the same input panics again.
type Panic struct {
	Value any
	Stack []byte
}

func (p *Panic) Error() string   { return fmt.Sprintf("panic: %v", p.Value) }
func (p *Panic) Permanent() bool { return true }

// LogValue logs the stack along with the value.
func (p *Panic) LogValue() slog.Value {
	return slog.GroupValue(slog.String("panic", fmt.Sprint(p.Value)), slog.String("stack", string(p.Stack)))
}

// Catch turns what recover returned into an error, counting it; nil stays
// nil. A handler that aborts its response on purpose, with
// http.ErrAbortHandler, panics on.
func Catch(where string, recovered any) error {
	if recovered == nil {
		return nil
	}
	if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
		panic(recovered)
	}
	Panics.WithLabelValues(where).Inc()
	return &Panic{Value: recovered, Stack: debug.Stack()}
}

// Do runs fn and returns its error, or the panic it recovered from.
func Do(where string, fn func() error) (err error) {
	defer func() {
		if caught := Catch(where, recover()); caught != nil {
			err = caught
		}
	}()
	return fn()
}
