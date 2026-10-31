package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func parseMarkdown(markdown, module, defaultPackage string) (*document, error) {
	doc := newDocument()
	blocks, err := extractBlocks("doc.md", module, []byte(markdown))
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		if err := doc.parseBlock(b, defaultPackage); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// The sketches in interfaces.md are proto with comments, "..." elisions, one-line messages, several packages per
// block, and option bodies; every definition and type reference keeps its Markdown line.
func TestParseToleratesSketches(t *testing.T) {
	markdown := strings.Join([]string{
		"Intro",
		"```protobuf",
		"package idekube.a.v1;",
		"service S {   // perm: x ; 注释",
		"  rpc Get(GetRequest) returns (stream Item) { option (x.y) = { seconds: 3 }; }",
		"  /* multi",
		"     line */ rpc Put(stream Item) returns (google.protobuf.Empty);",
		"  ...",
		"}",
		"message Item { string id = 1; reserved 2, 3; reserved \"old\"; Kind kind = 4; enum Kind { K = 0; } map<string, Ref> refs = 5; }",
		"package idekube.b.v1;",
		"message Ref { oneof target { string id = 1; idekube.a.v1.Item item = 2; } ... }",
		"```",
		"```go",
		"type NotProto struct{}",
		"```",
	}, "\n")
	doc, err := parseMarkdown(markdown, "a", "idekube.a.v1")
	if err != nil {
		t.Fatal(err)
	}
	var defs []string
	for _, def := range doc.ordered {
		defs = append(defs, def.kind+" "+def.fullName)
	}
	if want := []string{"service idekube.a.v1.S", "message idekube.a.v1.Item", "enum idekube.a.v1.Item.Kind", "message idekube.b.v1.Ref"}; !slices.Equal(defs, want) {
		t.Errorf("definitions = %q, want %q", defs, want)
	}
	var refs []string
	for _, ref := range doc.references {
		refs = append(refs, fmt.Sprintf("%d: %s -> %s in %s", ref.line, ref.site, ref.name, ref.scope))
	}
	want := []string{
		"5: request of rpc idekube.a.v1.S.Get -> GetRequest in idekube.a.v1",
		"5: response of rpc idekube.a.v1.S.Get -> Item in idekube.a.v1",
		"7: request of rpc idekube.a.v1.S.Put -> Item in idekube.a.v1",
		"7: response of rpc idekube.a.v1.S.Put -> google.protobuf.Empty in idekube.a.v1",
		"10: field idekube.a.v1.Item.kind -> Kind in idekube.a.v1.Item",
		"10: field idekube.a.v1.Item.refs -> Ref in idekube.a.v1.Item",
		"12: field idekube.b.v1.Ref.item -> idekube.a.v1.Item in idekube.b.v1.Ref",
	}
	if !slices.Equal(refs, want) {
		t.Errorf("references:\n%s\nwant:\n%s", strings.Join(refs, "\n"), strings.Join(want, "\n"))
	}
}

func TestParseRejectsWhatItCannotRead(t *testing.T) {
	tests := []struct {
		name, markdown, module, defaultPackage, wantErr string
	}{
		{name: "unclosed fence", markdown: "```proto\nmessage A {}\n", wantErr: "doc.md:1: proto fence is never closed"},
		{name: "prose outside a comment", markdown: "```proto\nmessage A { 字段 x = 1; }\n```", wantErr: "doc.md:2: unexpected \"字\""},
		{name: "unterminated comment", markdown: "```proto\n/* open\nmessage A {}\n```", wantErr: "doc.md:2: unterminated block comment"},
		{name: "field without number", markdown: "```proto\nmessage A { string name; }\n```", wantErr: "doc.md:2: expected \"=\", found \";\""},
		{name: "rpc without returns", markdown: "```proto\nservice S { rpc Get(A) (B); }\n```", wantErr: "expected \"returns\""},
		{name: "unknown statement", markdown: "```proto\nfoo bar;\n```", wantErr: "doc.md:2: expected a top-level declaration"},
		{name: "unclosed message", markdown: "```proto\nmessage A { string id = 1;\n```", wantErr: "message idekube.a.v1.A is never closed"},
		{name: "no package for an unmapped module", markdown: "```proto\nmessage A {}\n```", module: "plugin-framework", defaultPackage: "idekube.plugin-framework.v1",
			wantErr: "pass -module plugin-framework=<module>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			module, defaultPackage := tt.module, tt.defaultPackage
			if module == "" {
				module, defaultPackage = "a", "idekube.a.v1"
			}
			if _, err := parseMarkdown(tt.markdown, module, defaultPackage); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
