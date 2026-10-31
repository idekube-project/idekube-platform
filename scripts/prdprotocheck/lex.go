package main

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// A block is the body of one ```proto or ```protobuf fence of a Markdown file.
type block struct {
	file      string
	module    string
	firstLine int
	text      string
}

func extractBlocks(file, module string, content []byte) ([]block, error) {
	open := regexp.MustCompile("^\\s*```(proto|protobuf)\\s*$")
	closing := regexp.MustCompile("^\\s*```\\s*$")
	var blocks []block
	var current *block
	var body strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), len(content)+1)
	line := 0
	for scanner.Scan() {
		line++
		text := scanner.Text()
		switch {
		case current == nil && open.MatchString(text):
			current = &block{file: file, module: module, firstLine: line + 1}
			body.Reset()
		case current != nil && closing.MatchString(text):
			current.text = body.String()
			blocks = append(blocks, *current)
			current = nil
		case current != nil:
			body.WriteString(text)
			body.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if current != nil {
		return nil, fmt.Errorf("%s:%d: proto fence is never closed", file, current.firstLine-1)
	}
	return blocks, nil
}

type tokenKind int

const (
	tokenIdent tokenKind = iota
	tokenString
	tokenNumber
	tokenPunct
	tokenEllipsis
)

type token struct {
	kind tokenKind
	text string
	line int
}

// tokenize drops comments and keeps the Markdown line of every token. A character that is not proto syntax outside a
// comment or string is an error, so that a sketch the parser cannot read never passes silently.
func tokenize(b block) ([]token, error) {
	src := b.text
	line := b.firstLine
	var tokens []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("%s:%d: unterminated block comment", b.file, line)
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(src) && src[j] != c && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(src) || src[j] != c {
				return nil, fmt.Errorf("%s:%d: unterminated string", b.file, line)
			}
			tokens = append(tokens, token{kind: tokenString, text: src[i : j+1], line: line})
			i = j + 1
		case strings.HasPrefix(src[i:], "..."):
			tokens = append(tokens, token{kind: tokenEllipsis, text: "...", line: line})
			i += 3
		case isIdentStart(c) || (c == '.' && i+1 < len(src) && isIdentStart(src[i+1])):
			j := i + 1
			for j < len(src) && (isIdentPart(src[j]) || (src[j] == '.' && j+1 < len(src) && isIdentStart(src[j+1]))) {
				j++
			}
			tokens = append(tokens, token{kind: tokenIdent, text: src[i:j], line: line})
			i = j
		case isDigit(c) || (c == '-' && i+1 < len(src) && isDigit(src[i+1])):
			j := i + 1
			for j < len(src) && (isIdentPart(src[j]) || src[j] == '.') {
				j++
			}
			tokens = append(tokens, token{kind: tokenNumber, text: src[i:j], line: line})
			i = j
		case strings.ContainsRune("{}()[]<>;=,:", rune(c)):
			tokens = append(tokens, token{kind: tokenPunct, text: string(c), line: line})
			i++
		default:
			return nil, fmt.Errorf("%s:%d: unexpected %q outside a comment in a proto block", b.file, line, firstRune(src[i:]))
		}
	}
	return tokens, nil
}

func isIdentStart(c byte) bool { return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }
func isIdentPart(c byte) bool  { return isIdentStart(c) || isDigit(c) }
func isDigit(c byte) bool      { return '0' <= c && c <= '9' }

func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}
