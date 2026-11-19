package auth

import (
	"encoding/json"
	"testing"
)

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestFilterFollowsMongoDBSemantics(t *testing.T) {
	user := decode(t, `{
		"org": {"id": "26000", "name": "Lab"},
		"groups": ["staff", "gpu"],
		"emails": [{"address": "a@x.org", "verified": true}],
		"age": 42
	}`)
	for query, want := range map[string]bool{
		`{}`:                  true,
		`{"org.id": "26000"}`: true,
		`{"org.id": "1"}`:     false,
		`{"groups": "gpu"}`:   true,
		`{"groups": {"$in": ["admin", "staff"]}}`:            true,
		`{"groups": {"$nin": ["staff"]}}`:                    false,
		`{"emails.verified": true}`:                          true,
		`{"age": {"$gte": 18, "$lt": 65}}`:                   true,
		`{"age": {"$gt": 42}}`:                               false,
		`{"age": 42.0}`:                                      true,
		`{"missing": {"$exists": false}}`:                    true,
		`{"org.name": {"$regex": "^lab$", "$options": "i"}}`: true,
		`{"org.name": {"$not": {"$regex": "^Lab"}}}`:         false,
		`{"$or": [{"org.id": "1"}, {"groups": "gpu"}]}`:      true,
		`{"$and": [{"org.id": "26000"}, {"groups": "x"}]}`:   false,
		`{"$nor": [{"org.id": "1"}]}`:                        true,
		`{"org.id": {"$ne": "26000"}}`:                       false,
	} {
		if got := matches(decode(t, query), normalize(user)); got != want {
			t.Errorf("%s: got %v, want %v", query, got, want)
		}
	}
}

func TestPickReadsBareAndRootedPaths(t *testing.T) {
	info := map[string]any{"entities": []any{map[string]any{"id": json.Number("42")}}}
	document, err := pick(info, "entities[0]")
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := pick(document, "id")
	if claimText(subject) != "42" {
		t.Errorf("got %q", claimText(subject))
	}
	root, _ := pick(info, "$")
	if root == nil {
		t.Error("$ selects the document itself")
	}
	if missing, _ := pick(info, "nope"); truthy(missing) {
		t.Error("a missing path is falsy")
	}
}
