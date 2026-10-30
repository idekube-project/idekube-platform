// Package sqlscan tokenizes PostgreSQL statement text, including the platform's scope marker extension.
package sqlscan

import (
	"fmt"
	"strings"
)

type Kind int

const (
	// Word is an unquoted identifier or keyword.
	Word Kind = iota + 1
	// QuotedIdent is a double-quoted identifier; Text holds the unescaped name.
	QuotedIdent
	// String is any string constant, including escape, bit, Unicode, and dollar-quoted forms.
	String
	// Param is a positional parameter such as $1.
	Param
	// ScopeMarker is {scope:<column>}; Text holds the column. PostgreSQL rejects the braces, so unexpanded text fails closed.
	ScopeMarker
	Number
	// Punct is any other single byte: operators, parentheses, commas, dots, semicolons.
	Punct
)

type Token struct {
	Kind  Kind
	Text  string
	Start int
	End   int
}

const scopeMarkerPrefix = "scope:"

// Scan tokenizes sql, skipping whitespace and comments, and fails on unterminated constructs and malformed markers.
func Scan(sql string) ([]Token, error) {
	s := scanner{src: sql, strict: true}
	return s.run()
}

// ScanLenient never fails: unterminated constructs run to the end of the input and malformed markers become Punct.
// It suits text that may not be SQL at all, such as arbitrary string literals inspected by static checks.
func ScanLenient(sql string) []Token {
	s := scanner{src: sql}
	tokens, _ := s.run()
	return tokens
}

type scanner struct {
	src    string
	pos    int
	strict bool
	tokens []Token
}

func (s *scanner) run() ([]Token, error) {
	for s.pos < len(s.src) {
		if err := s.next(); err != nil {
			return s.tokens, err
		}
	}
	return s.tokens, nil
}

func (s *scanner) next() error {
	c := s.src[s.pos]
	switch {
	case isSpace(c):
		s.pos++
		return nil
	case c == '-' && s.peek(1) == '-':
		s.skipLineComment()
		return nil
	case c == '/' && s.peek(1) == '*':
		return s.skipBlockComment()
	case c == '\'':
		return s.quoted(s.pos, s.pos, false)
	case c == '"':
		return s.quotedIdent(s.pos, s.pos)
	case c == '$':
		return s.dollar()
	case c == '{':
		return s.marker()
	case isIdentStart(c):
		return s.word()
	case isDigit(c) || (c == '.' && isDigit(s.peek(1))):
		s.number()
		return nil
	default:
		s.emit(Punct, s.pos, s.pos+1, s.src[s.pos:s.pos+1])
		return nil
	}
}

func (s *scanner) peek(offset int) byte {
	if s.pos+offset < len(s.src) {
		return s.src[s.pos+offset]
	}
	return 0
}

func (s *scanner) emit(kind Kind, start, end int, text string) {
	s.tokens = append(s.tokens, Token{Kind: kind, Text: text, Start: start, End: end})
	s.pos = end
}

func (s *scanner) fail(start int, format string, args ...any) error {
	if s.strict {
		return fmt.Errorf("sqlscan: offset %d: %s", start, fmt.Sprintf(format, args...))
	}
	return nil
}

func (s *scanner) skipLineComment() {
	end := strings.IndexByte(s.src[s.pos:], '\n')
	if end < 0 {
		s.pos = len(s.src)
		return
	}
	s.pos += end + 1
}

func (s *scanner) skipBlockComment() error {
	start := s.pos
	depth := 0
	for s.pos < len(s.src) {
		switch {
		case s.src[s.pos] == '/' && s.peek(1) == '*':
			depth++
			s.pos += 2
		case s.src[s.pos] == '*' && s.peek(1) == '/':
			depth--
			s.pos += 2
			if depth == 0 {
				return nil
			}
		default:
			s.pos++
		}
	}
	return s.fail(start, "unterminated block comment")
}

// quoted scans a single-quoted string whose opening quote is at quote; start includes any prefix such as E or U&.
func (s *scanner) quoted(start, quote int, backslashEscapes bool) error {
	i := quote + 1
	for i < len(s.src) {
		switch s.src[i] {
		case '\\':
			if backslashEscapes {
				i += 2
				continue
			}
		case '\'':
			if i+1 < len(s.src) && s.src[i+1] == '\'' {
				i += 2
				continue
			}
			s.emit(String, start, i+1, s.src[start:i+1])
			return nil
		}
		i++
	}
	s.emit(String, start, len(s.src), s.src[start:])
	return s.fail(start, "unterminated string constant")
}

func (s *scanner) quotedIdent(start, quote int) error {
	var name strings.Builder
	i := quote + 1
	for i < len(s.src) {
		if s.src[i] == '"' {
			if i+1 < len(s.src) && s.src[i+1] == '"' {
				name.WriteByte('"')
				i += 2
				continue
			}
			s.emit(QuotedIdent, start, i+1, name.String())
			return nil
		}
		name.WriteByte(s.src[i])
		i++
	}
	s.emit(QuotedIdent, start, len(s.src), name.String())
	return s.fail(start, "unterminated quoted identifier")
}

func (s *scanner) dollar() error {
	start := s.pos
	if isDigit(s.peek(1)) {
		end := start + 1
		for end < len(s.src) && isDigit(s.src[end]) {
			end++
		}
		s.emit(Param, start, end, s.src[start:end])
		return nil
	}
	end := start + 1
	if end < len(s.src) && isIdentStart(s.src[end]) {
		end++
		for end < len(s.src) && isTagPart(s.src[end]) {
			end++
		}
	}
	if end >= len(s.src) || s.src[end] != '$' {
		s.emit(Punct, start, start+1, "$")
		return nil
	}
	tag := s.src[start : end+1]
	closing := strings.Index(s.src[end+1:], tag)
	if closing < 0 {
		s.emit(String, start, len(s.src), s.src[start:])
		return s.fail(start, "unterminated dollar-quoted string %s", tag)
	}
	stop := end + 1 + closing + len(tag)
	s.emit(String, start, stop, s.src[start:stop])
	return nil
}

func (s *scanner) marker() error {
	start := s.pos
	closing := strings.IndexByte(s.src[start:], '}')
	if closing < 0 {
		s.emit(Punct, start, start+1, "{")
		return s.fail(start, "unterminated marker")
	}
	body := s.src[start+1 : start+closing]
	column, ok := strings.CutPrefix(body, scopeMarkerPrefix)
	if !ok || !isColumnRef(column) {
		s.emit(Punct, start, start+1, "{")
		return s.fail(start, "malformed marker {%s}: want {%s<column>} with a plain or table-qualified column", body, scopeMarkerPrefix)
	}
	s.emit(ScopeMarker, start, start+closing+1, column)
	return nil
}

func (s *scanner) word() error {
	start := s.pos
	end := start + 1
	for end < len(s.src) && isIdentPart(s.src[end]) {
		end++
	}
	text := s.src[start:end]
	if end < len(s.src) {
		switch {
		case s.src[end] == '\'' && isStringPrefix(text):
			return s.quoted(start, end, strings.EqualFold(text, "e"))
		case strings.EqualFold(text, "u") && s.src[end] == '&' && end+1 < len(s.src):
			switch s.src[end+1] {
			case '\'':
				return s.quoted(start, end+1, false)
			case '"':
				return s.quotedIdent(start, end+1)
			}
		}
	}
	s.emit(Word, start, end, text)
	return nil
}

func (s *scanner) number() {
	start := s.pos
	end := start
	for end < len(s.src) {
		c := s.src[end]
		switch {
		case isDigit(c) || isLetter(c) || c == '_' || c == '.':
			end++
		case (c == '+' || c == '-') && end > start && (s.src[end-1] == 'e' || s.src[end-1] == 'E') && end+1 < len(s.src) && isDigit(s.src[end+1]):
			end++
		default:
			s.emit(Number, start, end, s.src[start:end])
			return
		}
	}
	s.emit(Number, start, end, s.src[start:end])
}

func isStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "e", "b", "x", "n":
		return true
	}
	return false
}

func isColumnRef(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || !isIdentStart(p[0]) || p[0] >= 0x80 {
			return false
		}
		for i := 1; i < len(p); i++ {
			if !isIdentPart(p[i]) || p[i] == '$' || p[i] >= 0x80 {
				return false
			}
		}
	}
	return true
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isIdentStart(c byte) bool { return isLetter(c) || c == '_' || c >= 0x80 }

func isIdentPart(c byte) bool { return isIdentStart(c) || isDigit(c) || c == '$' }

func isTagPart(c byte) bool { return isIdentStart(c) || isDigit(c) }
