package db

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

// Fragment is a piece of SQL with its own $1..$n arguments; Join and And renumber placeholders when combining fragments.
type Fragment struct {
	SQL  string
	Args []any
}

// Join concatenates fragments with sep. Each fragment numbers its placeholders from $1; Join shifts them past the
// arguments of the fragments before it, so fragments compose without knowing their position.
func Join(sep string, parts ...Fragment) (Fragment, error) {
	var sql strings.Builder
	var args []any
	for i, part := range parts {
		shifted, err := renumber(part.SQL, len(args), len(part.Args))
		if err != nil {
			return Fragment{}, fmt.Errorf("db: fragment %d: %w", i, err)
		}
		if i > 0 {
			sql.WriteString(sep)
		}
		sql.WriteString(shifted)
		args = append(args, part.Args...)
	}
	return Fragment{SQL: sql.String(), Args: args}, nil
}

// And parenthesizes each predicate before joining them, so OR inside a part cannot change the precedence.
func And(parts ...Fragment) (Fragment, error) {
	if len(parts) == 0 {
		return Fragment{SQL: "TRUE"}, nil
	}
	wrapped := make([]Fragment, len(parts))
	for i, part := range parts {
		wrapped[i] = Fragment{SQL: "(" + part.SQL + ")", Args: part.Args}
	}
	return Join(" AND ", wrapped...)
}

// renumber adds offset to every placeholder of sql and rejects placeholders beyond nargs, which would otherwise bind
// another fragment's argument.
func renumber(sql string, offset, nargs int) (string, error) {
	tokens, err := sqlscan.Scan(sql)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	last := 0
	for _, t := range tokens {
		if t.Kind != sqlscan.Param {
			continue
		}
		n, err := paramIndex(t, nargs)
		if err != nil {
			return "", err
		}
		b.WriteString(sql[last:t.Start])
		b.WriteString("$" + strconv.Itoa(n+offset))
		last = t.End
	}
	b.WriteString(sql[last:])
	return b.String(), nil
}

func paramIndex(t sqlscan.Token, nargs int) (int, error) {
	n, err := strconv.Atoi(t.Text[1:])
	if err != nil || n < 1 || n > nargs {
		return 0, fmt.Errorf("placeholder %s outside its %d argument(s)", t.Text, nargs)
	}
	return n, nil
}
