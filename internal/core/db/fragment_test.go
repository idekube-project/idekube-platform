package db

import (
	"reflect"
	"testing"
)

func TestJoinRenumbersPlaceholders(t *testing.T) {
	tests := []struct {
		name  string
		sep   string
		parts []Fragment
		want  Fragment
	}{
		{
			name: "no parts",
			want: Fragment{},
		},
		{
			name:  "single fragment keeps numbering",
			sep:   " AND ",
			parts: []Fragment{{SQL: "a = $1 AND b = $2", Args: []any{1, 2}}},
			want:  Fragment{SQL: "a = $1 AND b = $2", Args: []any{1, 2}},
		},
		{
			name: "later fragments shift past earlier arguments",
			sep:  " ",
			parts: []Fragment{
				{SQL: "UPDATE t SET phase = $1 WHERE id = $2 AND", Args: []any{"RUNNING", "w1"}},
				{SQL: "EXISTS (SELECT 1 FROM l WHERE l.id = $1 AND l.epoch = $2)", Args: []any{"s1", 7}},
				{SQL: "AND generation = $1", Args: []any{3}},
			},
			want: Fragment{
				SQL:  "UPDATE t SET phase = $1 WHERE id = $2 AND EXISTS (SELECT 1 FROM l WHERE l.id = $3 AND l.epoch = $4) AND generation = $5",
				Args: []any{"RUNNING", "w1", "s1", 7, 3},
			},
		},
		{
			name: "repeated placeholder and argument-free fragment",
			sep:  " AND ",
			parts: []Fragment{
				{SQL: "TRUE"},
				{SQL: "(a = $1 OR b = $1)", Args: []any{"x"}},
			},
			want: Fragment{SQL: "TRUE AND (a = $1 OR b = $1)", Args: []any{"x"}},
		},
		{
			name: "placeholders in strings, comments, and dollar quotes stay put",
			sep:  " AND ",
			parts: []Fragment{
				{SQL: "x = $1", Args: []any{0}},
				{SQL: "note = '$1' AND body = $q$ $1 $q$ /* $1 */ AND y = $1 -- $1", Args: []any{1}},
			},
			want: Fragment{SQL: "x = $1 AND note = '$1' AND body = $q$ $1 $q$ /* $1 */ AND y = $2 -- $1", Args: []any{0, 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Join(tt.sep, tt.parts...)
			if err != nil {
				t.Fatalf("Join: %v", err)
			}
			if got.SQL != tt.want.SQL || !reflect.DeepEqual(got.Args, tt.want.Args) {
				t.Fatalf("Join = %q %v, want %q %v", got.SQL, got.Args, tt.want.SQL, tt.want.Args)
			}
		})
	}
}

func TestJoinRejectsPlaceholdersOutsideTheirArguments(t *testing.T) {
	for _, part := range []Fragment{
		{SQL: "a = $2", Args: []any{1}},
		{SQL: "a = $1"},
		{SQL: "a = $0", Args: []any{1}},
		{SQL: "a = 'unterminated", Args: []any{1}},
	} {
		if _, err := Join(" AND ", Fragment{SQL: "z = $1", Args: []any{0}}, part); err == nil {
			t.Errorf("Join accepted %q with %d args", part.SQL, len(part.Args))
		}
	}
}

func TestAndParenthesizesEachPart(t *testing.T) {
	got, err := And(
		Fragment{SQL: "generation < $1 OR txid < pg_snapshot_xmin(pg_current_snapshot())", Args: []any{int64(2)}},
		Fragment{SQL: "category = ANY($1)", Args: []any{[]string{"AUDIT"}}},
	)
	if err != nil {
		t.Fatalf("And: %v", err)
	}
	want := "(generation < $1 OR txid < pg_snapshot_xmin(pg_current_snapshot())) AND (category = ANY($2))"
	if got.SQL != want || len(got.Args) != 2 {
		t.Fatalf("And = %q %v, want %q", got.SQL, got.Args, want)
	}
	empty, err := And()
	if err != nil || empty.SQL != "TRUE" || len(empty.Args) != 0 {
		t.Fatalf("And() = %+v, %v; want TRUE", empty, err)
	}
}

func TestJoinDoesNotAliasCallerArguments(t *testing.T) {
	first := Fragment{SQL: "a = $1", Args: make([]any, 1, 4)}
	first.Args[0] = "a"
	got, err := Join(" AND ", first, Fragment{SQL: "b = $1", Args: []any{"b"}})
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	got.Args[0] = "changed"
	if first.Args[0] != "a" {
		t.Fatalf("Join aliased the first fragment's arguments")
	}
}
