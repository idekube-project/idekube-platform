package db

import (
	"errors"
	"testing"
)

func TestAFinishedTransactionTakesNoMoreStatements(t *testing.T) {
	for name, finish := range map[string]func(*Tx){
		"committed":   func(tx *Tx) { _ = tx.Commit(t.Context()) },
		"rolled back": func(tx *Tx) { tx.Rollback(t.Context()) },
	} {
		tx := Begin(nil)
		finish(tx)
		if _, err := tx.Exec(t.Context(), "SELECT 1"); !errors.Is(err, ErrFinished) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
