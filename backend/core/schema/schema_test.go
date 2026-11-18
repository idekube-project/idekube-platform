package schema

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type item struct {
	Path string `json:"path" pattern:"^/"`
}

type doc struct {
	_     struct{} `json:"-" additionalProperties:"true"`
	Name  string   `json:"name" minLength:"1"`
	Port  int      `json:"port,omitempty" minimum:"1"`
	Items []item   `json:"items,omitempty"`
}

func TestValidateReportsEveryViolationWithItsPath(t *testing.T) {
	var document any
	if err := json.Unmarshal([]byte(`{"port": 0, "items": [{"path": "/"}, {"path": "x"}], "extra": true}`), &document); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range Validate[doc](document) {
		got = append(got, strings.Join(v.Path, "."))
	}
	slices.Sort(got)
	if want := []string{"", "items.1.path", "port"}; !slices.Equal(got, want) {
		t.Fatalf("violations at %q, want %q", got, want)
	}
}
