package safe

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestAPanicFailsItsUnitOnly(t *testing.T) {
	err := Do("test", func() error {
		var items []int
		return errors.New(strings.Repeat("x", items[3]))
	})
	var p *Panic
	if !errors.As(err, &p) || !p.Permanent() || !strings.Contains(string(p.Stack), "safe_test.go") {
		t.Fatalf("got %v", err)
	}
	if err := Do("test", func() error { return errors.New("plain") }); err.Error() != "plain" {
		t.Errorf("got %v", err)
	}
}

func TestAnAbortedResponseStillAborts(t *testing.T) {
	defer func() {
		if recovered, ok := recover().(error); !ok || !errors.Is(recovered, http.ErrAbortHandler) {
			t.Errorf("got %v", recovered)
		}
	}()
	_ = Do("test", func() error { panic(http.ErrAbortHandler) })
}
