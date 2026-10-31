package sqlscan

import (
	"strings"
	"testing"
)

type tok struct {
	kind Kind
	text string
}

func kinds(tokens []Token) []tok {
	out := make([]tok, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, tok{t.Kind, t.Text})
	}
	return out
}

func TestScan(t *testing.T) {
	tests := []struct {
		name string
		sql  string
		want []tok
	}{
		{
			name: "words params punct",
			sql:  "SELECT id FROM t WHERE a = $1 AND b=$12",
			want: []tok{{Word, "SELECT"}, {Word, "id"}, {Word, "FROM"}, {Word, "t"}, {Word, "WHERE"}, {Word, "a"}, {Punct, "="}, {Param, "$1"}, {Word, "AND"}, {Word, "b"}, {Punct, "="}, {Param, "$12"}},
		},
		{
			name: "placeholders inside strings and comments are not params",
			sql:  "SELECT '$1', E'it\\'s $2', 'a''$3' -- $4\n/* $5 /* nested $6 */ $7 */ $8",
			want: []tok{{Word, "SELECT"}, {String, "'$1'"}, {Punct, ","}, {String, "E'it\\'s $2'"}, {Punct, ","}, {String, "'a''$3'"}, {Param, "$8"}},
		},
		{
			name: "dollar quoting",
			sql:  "SELECT $$ $1 $$, $fn$ {scope:x} $fn$, $1",
			want: []tok{{Word, "SELECT"}, {String, "$$ $1 $$"}, {Punct, ","}, {String, "$fn$ {scope:x} $fn$"}, {Punct, ","}, {Param, "$1"}},
		},
		{
			name: "dollar inside identifier",
			sql:  "SELECT a$1 FROM t",
			want: []tok{{Word, "SELECT"}, {Word, "a$1"}, {Word, "FROM"}, {Word, "t"}},
		},
		{
			name: "quoted identifiers",
			sql:  `UPDATE "Team ""X""" SET U&"d\0061" = $1`,
			want: []tok{{Word, "UPDATE"}, {QuotedIdent, `Team "X"`}, {Word, "SET"}, {QuotedIdent, `d\0061`}, {Punct, "="}, {Param, "$1"}},
		},
		{
			name: "scope markers",
			sql:  "SELECT 1 FROM w WHERE {scope:w.team_id} AND {scope:team_id}",
			want: []tok{{Word, "SELECT"}, {Number, "1"}, {Word, "FROM"}, {Word, "w"}, {Word, "WHERE"}, {ScopeMarker, "w.team_id"}, {Word, "AND"}, {ScopeMarker, "team_id"}},
		},
		{
			name: "numbers and casts",
			sql:  "SELECT 1.5e-3, .5, $1::int",
			want: []tok{{Word, "SELECT"}, {Number, "1.5e-3"}, {Punct, ","}, {Number, ".5"}, {Punct, ","}, {Param, "$1"}, {Punct, ":"}, {Punct, ":"}, {Word, "int"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Scan(tt.sql)
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			gotKinds := kinds(got)
			if len(gotKinds) != len(tt.want) {
				t.Fatalf("got %d tokens %v, want %d %v", len(gotKinds), gotKinds, len(tt.want), tt.want)
			}
			for i := range tt.want {
				if gotKinds[i] != tt.want[i] {
					t.Errorf("token %d = %v, want %v", i, gotKinds[i], tt.want[i])
				}
			}
			for _, tk := range got {
				if tk.Kind != QuotedIdent && tk.Kind != ScopeMarker && tt.sql[tk.Start:tk.End] != tk.Text {
					t.Errorf("token %v does not match its source span %q", tk, tt.sql[tk.Start:tk.End])
				}
			}
		})
	}
}

func TestScanRejectsMalformedInput(t *testing.T) {
	for _, sql := range []string{
		"SELECT 'open",
		`SELECT "open`,
		"SELECT $tag$ open",
		"SELECT /* open",
		"SELECT {scope:team_id",
		"SELECT {other:team_id}",
		"SELECT {scope:}",
		"SELECT {scope:a.b.c}",
		"SELECT {scope:team_id; DROP TABLE x}",
	} {
		if _, err := Scan(sql); err == nil {
			t.Errorf("Scan(%q) succeeded, want error", sql)
		}
	}
}

func TestScanLenientKeepsGoing(t *testing.T) {
	tokens := ScanLenient("{name} SELECT * FROM widgets WHERE x = 'unterminated")
	var words []string
	for _, tk := range tokens {
		if tk.Kind == Word {
			words = append(words, tk.Text)
		}
	}
	if got := strings.Join(words, " "); got != "name SELECT FROM widgets WHERE x" {
		t.Fatalf("words = %q", got)
	}
	if last := tokens[len(tokens)-1]; last.Kind != String {
		t.Fatalf("last token = %v, want the unterminated string", last)
	}
}
