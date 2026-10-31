package main

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	kindMessage = "message"
	kindEnum    = "enum"
	kindService = "service"
)

type definition struct {
	fullName string
	kind     string
	pkg      string
	module   string
	file     string
	line     int
	fields   []*reference // type references of a message's fields
	methods  []*method
}

type method struct {
	name     string
	request  *reference
	response *reference
}

// A reference is a message or enum type named in an RPC signature, a field, or an extend target.
type reference struct {
	name   string // as written; empty for a "..." placeholder
	scope  string // full name of the innermost enclosing package or message
	owner  string // full name of the message or <service>.<rpc> that holds the reference
	pkg    string
	module string
	file   string
	line   int
	site   string
}

// A document is what the proto blocks of every interfaces.md define and reference.
type document struct {
	definitions map[string]*definition
	ordered     []*definition
	duplicates  []*definition
	references  []*reference
}

func newDocument() *document {
	return &document{definitions: map[string]*definition{}}
}

type parser struct {
	doc            *document
	block          block
	tokens         []token
	pos            int
	pkg            string
	defaultPackage string
}

// parseBlock reads one proto block. Definitions before any package statement belong to defaultPackage, the platform
// package of the block's module.
func (d *document) parseBlock(b block, defaultPackage string) error {
	tokens, err := tokenize(b)
	if err != nil {
		return err
	}
	p := &parser{doc: d, block: b, tokens: tokens, defaultPackage: defaultPackage}
	return p.parseFile()
}

func (p *parser) parseFile() error {
	for !p.done() {
		tok := p.next()
		switch {
		case tok.kind == tokenEllipsis || tok.text == ";":
		case tok.kind != tokenIdent:
			return p.errorf(tok, "a top-level declaration")
		case tok.text == "package":
			name, err := p.ident()
			if err != nil {
				return err
			}
			p.pkg = name
			if err := p.punct(";"); err != nil {
				return err
			}
		case tok.text == "syntax" || tok.text == "edition" || tok.text == "import" || tok.text == "option":
			if err := p.skipStatement(); err != nil {
				return err
			}
		case tok.text == kindMessage || tok.text == kindEnum || tok.text == kindService || tok.text == "extend":
			pkg, err := p.packageName(tok)
			if err != nil {
				return err
			}
			if err := p.parseDeclaration(tok, pkg); err != nil {
				return err
			}
		default:
			return p.errorf(tok, "a top-level declaration")
		}
	}
	return nil
}

func (p *parser) packageName(at token) (string, error) {
	if p.pkg != "" {
		return p.pkg, nil
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`).MatchString(p.defaultPackage) {
		return "", fmt.Errorf("%s:%d: proto block without a package statement in module %q, which maps to no valid package %q; pass -module %s=<module>",
			p.block.file, at.line, p.block.module, p.defaultPackage, p.block.module)
	}
	return p.defaultPackage, nil
}

// parseDeclaration parses the message, enum, service, or extend whose keyword was just read, inside scope.
func (p *parser) parseDeclaration(keyword token, scope string) error {
	if keyword.text == "extend" {
		return p.parseExtend(keyword, scope)
	}
	name, err := p.ident()
	if err != nil {
		return err
	}
	def := p.define(scope+"."+name, keyword.text, keyword.line)
	if err := p.punct("{"); err != nil {
		return err
	}
	switch keyword.text {
	case kindMessage:
		return p.parseMessageBody(def)
	case kindService:
		return p.parseServiceBody(def)
	default:
		return p.skipBalanced("{", "}")
	}
}

func (p *parser) define(fullName, kind string, line int) *definition {
	def := &definition{fullName: fullName, kind: kind, pkg: p.currentPackage(), module: p.block.module, file: p.block.file, line: line}
	if _, exists := p.doc.definitions[fullName]; exists {
		p.doc.duplicates = append(p.doc.duplicates, def)
		return def
	}
	p.doc.definitions[fullName] = def
	p.doc.ordered = append(p.doc.ordered, def)
	return def
}

func (p *parser) currentPackage() string {
	if p.pkg != "" {
		return p.pkg
	}
	return p.defaultPackage
}

func (p *parser) parseMessageBody(message *definition) error {
	for {
		if p.done() {
			return fmt.Errorf("%s: message %s is never closed", p.block.file, message.fullName)
		}
		tok := p.next()
		switch {
		case tok.text == "}" && tok.kind == tokenPunct:
			return nil
		case tok.kind == tokenEllipsis || tok.text == ";":
		case tok.kind != tokenIdent:
			return p.errorf(tok, "a field or declaration in message "+message.fullName)
		case tok.text == kindMessage || tok.text == kindEnum || tok.text == "extend":
			if err := p.parseDeclaration(tok, message.fullName); err != nil {
				return err
			}
		case tok.text == "oneof":
			if err := p.parseOneof(message); err != nil {
				return err
			}
		case tok.text == "reserved" || tok.text == "extensions" || tok.text == "option":
			if err := p.skipStatement(); err != nil {
				return err
			}
		default:
			p.pos--
			if err := p.parseField(message, message.fullName); err != nil {
				return err
			}
		}
	}
}

func (p *parser) parseServiceBody(service *definition) error {
	for {
		if p.done() {
			return fmt.Errorf("%s: service %s is never closed", p.block.file, service.fullName)
		}
		tok := p.next()
		switch {
		case tok.text == "}" && tok.kind == tokenPunct:
			return nil
		case tok.kind == tokenEllipsis || tok.text == ";":
		case tok.text == "option":
			if err := p.skipStatement(); err != nil {
				return err
			}
		case tok.text == "rpc":
			if err := p.parseRPC(service); err != nil {
				return err
			}
		default:
			return p.errorf(tok, "an rpc or option in service "+service.fullName)
		}
	}
}

// parseRPC reads Name([stream] Request) returns ([stream] Response) followed by ";" or an option body.
func (p *parser) parseRPC(service *definition) error {
	name, err := p.ident()
	if err != nil {
		return err
	}
	m := &method{name: name}
	if m.request, err = p.rpcType(service, name, "request"); err != nil {
		return err
	}
	if tok := p.next(); tok.text != "returns" {
		return p.errorf(tok, `"returns"`)
	}
	if m.response, err = p.rpcType(service, name, "response"); err != nil {
		return err
	}
	switch tok := p.peek(); tok.text {
	case ";":
		p.pos++
	case "{":
		p.pos++
		if err := p.skipBalanced("{", "}"); err != nil {
			return err
		}
		if p.peek().text == ";" {
			p.pos++
		}
	default:
		return p.errorf(tok, `";" or an option body`)
	}
	service.methods = append(service.methods, m)
	return nil
}

func (p *parser) rpcType(service *definition, rpc, role string) (*reference, error) {
	if err := p.punct("("); err != nil {
		return nil, err
	}
	tok := p.next()
	if tok.text == "stream" && p.peek().text != ")" {
		tok = p.next()
	}
	owner := service.fullName + "." + rpc
	site := role + " of rpc " + owner
	var ref *reference
	switch tok.kind {
	case tokenEllipsis:
		ref = p.reference("", service.pkg, owner, tok.line, site)
	case tokenIdent:
		ref = p.reference(tok.text, service.pkg, owner, tok.line, site)
	default:
		return nil, p.errorf(tok, "the "+role+" type of rpc "+rpc)
	}
	return ref, p.punct(")")
}

func (p *parser) parseOneof(message *definition) error {
	if _, err := p.ident(); err != nil {
		return err
	}
	if err := p.punct("{"); err != nil {
		return err
	}
	for {
		if p.done() {
			return fmt.Errorf("%s: a oneof of %s is never closed", p.block.file, message.fullName)
		}
		switch tok := p.peek(); {
		case tok.text == "}" && tok.kind == tokenPunct:
			p.pos++
			return nil
		case tok.text == "option":
			p.pos++
			if err := p.skipStatement(); err != nil {
				return err
			}
		case tok.kind == tokenEllipsis || tok.text == ";":
			p.pos++
		default:
			if err := p.parseField(message, message.fullName); err != nil {
				return err
			}
		}
	}
}

// parseField reads [label] Type name = N [options]; or map<K, V> name = N [options]; and records the type reference
// on message (nil for extend fields, which are recorded as document references only).
func (p *parser) parseField(message *definition, scope string) error {
	tok := p.next()
	if tok.text == "repeated" || tok.text == "optional" || tok.text == "required" {
		tok = p.next()
	}
	typeName := tok.text
	if tok.kind != tokenIdent {
		return p.errorf(tok, "a field type")
	}
	if tok.text == "map" && p.peek().text == "<" {
		p.pos++
		if _, err := p.ident(); err != nil {
			return err
		}
		if err := p.punct(","); err != nil {
			return err
		}
		value, err := p.ident()
		if err != nil {
			return err
		}
		if err := p.punct(">"); err != nil {
			return err
		}
		typeName = value
	}
	name, err := p.ident()
	if err != nil {
		return err
	}
	if err := p.punct("="); err != nil {
		return err
	}
	if number := p.next(); number.kind != tokenNumber {
		return p.errorf(number, "a field number")
	}
	if p.peek().text == "[" {
		p.pos++
		if err := p.skipBalanced("[", "]"); err != nil {
			return err
		}
	}
	if err := p.punct(";"); err != nil {
		return err
	}
	if isScalar(typeName) {
		return nil
	}
	site, owner := "extend field "+name, ""
	if message != nil {
		site, owner = "field "+message.fullName+"."+name, message.fullName
	}
	ref := p.reference(typeName, scope, owner, tok.line, site)
	if message != nil {
		message.fields = append(message.fields, ref)
	}
	return nil
}

func (p *parser) parseExtend(keyword token, scope string) error {
	target, err := p.ident()
	if err != nil {
		return err
	}
	p.reference(target, scope, "", keyword.line, "extend target")
	if err := p.punct("{"); err != nil {
		return err
	}
	for {
		if p.done() {
			return fmt.Errorf("%s: extend %s is never closed", p.block.file, target)
		}
		if tok := p.peek(); tok.text == "}" && tok.kind == tokenPunct {
			p.pos++
			return nil
		}
		if err := p.parseField(nil, scope); err != nil {
			return err
		}
	}
}

func (p *parser) reference(name, scope, owner string, line int, site string) *reference {
	ref := &reference{name: name, scope: scope, owner: owner, pkg: p.currentPackage(), module: p.block.module, file: p.block.file, line: line, site: site}
	p.doc.references = append(p.doc.references, ref)
	return ref
}

func isScalar(name string) bool {
	switch name {
	case "double", "float", "int32", "int64", "uint32", "uint64", "sint32", "sint64",
		"fixed32", "fixed64", "sfixed32", "sfixed64", "bool", "string", "bytes":
		return true
	}
	return false
}

func (p *parser) done() bool { return p.pos >= len(p.tokens) }

func (p *parser) peek() token {
	if p.done() {
		return token{}
	}
	return p.tokens[p.pos]
}

func (p *parser) next() token {
	tok := p.peek()
	p.pos++
	return tok
}

func (p *parser) ident() (string, error) {
	tok := p.next()
	if tok.kind != tokenIdent {
		return "", p.errorf(tok, "a name")
	}
	return tok.text, nil
}

func (p *parser) punct(want string) error {
	if tok := p.next(); tok.kind != tokenPunct || tok.text != want {
		return p.errorf(tok, fmt.Sprintf("%q", want))
	}
	return nil
}

// skipStatement skips to the end of the statement, past any bracketed option value.
func (p *parser) skipStatement() error {
	depth := 0
	for !p.done() {
		tok := p.next()
		if tok.kind != tokenPunct {
			continue
		}
		switch tok.text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			if depth == 0 {
				return p.errorf(tok, `";"`)
			}
			depth--
		case ";":
			if depth == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: statement is never terminated with \";\"", p.block.file)
}

// skipBalanced skips past the closer that matches an opener already consumed.
func (p *parser) skipBalanced(opener, closer string) error {
	depth := 1
	for !p.done() {
		tok := p.next()
		if tok.kind != tokenPunct {
			continue
		}
		switch tok.text {
		case opener:
			depth++
		case closer:
			if depth--; depth == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: %q is never closed", p.block.file, opener)
}

func (p *parser) errorf(tok token, want string) error {
	if tok.text == "" {
		return fmt.Errorf("%s: expected %s, found the end of the block", p.block.file, want)
	}
	return fmt.Errorf("%s:%d: expected %s, found %q", p.block.file, tok.line, want, strings.TrimSpace(tok.text))
}
