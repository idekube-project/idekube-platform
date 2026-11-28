package branding

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
	xmlNS   = "http://www.w3.org/XML/1998/namespace"

	maxSVGDepth = 128
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Elements stripped along with their entire subtree because they execute code,
// embed active documents, or break out of vector rendering.
var blockedSVGElements = map[string]bool{
	"script":        true,
	"foreignobject": true,
	"iframe":        true,
	"object":        true,
	"embed":         true,
	"applet":        true,
	"frame":         true,
	"frameset":      true,
	"meta":          true,
	"link":          true,
	"base":          true,
	"form":          true,
	"input":         true,
	"button":        true,
	"textarea":      true,
	"select":        true,
	"handler":       true,
	"listener":      true,
	"noscript":      true,
	"audio":         true,
	"video":         true,
	"canvas":        true,
}

var animationSVGElements = map[string]bool{
	"animate":          true,
	"animatecolor":     true,
	"animatemotion":    true,
	"animatetransform": true,
	"set":              true,
}

var blockedSVGAttrs = map[string]bool{
	"action":     true,
	"background": true,
	"codebase":   true,
	"data":       true,
	"dynsrc":     true,
	"formaction": true,
	"lowsrc":     true,
	"poster":     true,
	"src":        true,
	"srcdoc":     true,
}

var (
	cssCommentRe    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssImportRe     = regexp.MustCompile(`(?is)@import\b[^;]*(?:;|$)`)
	cssExpressionRe = regexp.MustCompile(`(?is)(?:expression\s*\(|-moz-binding\s*:|behavior\s*:)[^;{}]*`)
)

// isSVG reports whether raw begins with an SVG root element after an optional
// UTF-8 BOM, XML declaration, comments or DOCTYPE.
func isSVG(raw []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if len(trimmed) == 0 || trimmed[0] != '<' {
		return false
	}
	dec := xml.NewDecoder(bytes.NewReader(trimmed))
	dec.Strict = true
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.ProcInst, xml.Comment, xml.Directive:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return false
			}
		case xml.StartElement:
			return strings.EqualFold(t.Name.Local, "svg") && (t.Name.Space == "" || t.Name.Space == svgNS)
		default:
			return false
		}
	}
}

// sanitizeSVG parses an SVG XML document and re-serializes it without scripts,
// event handlers, foreignObject, unsafe URIs, DTDs or non-SVG elements.
func sanitizeSVG(raw []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, utf8BOM))
	if len(trimmed) == 0 || trimmed[0] != '<' {
		return nil, errors.New("not an SVG document")
	}

	dec := xml.NewDecoder(bytes.NewReader(trimmed))
	dec.Strict = true

	var out bytes.Buffer
	var styleBuf strings.Builder
	var stack []string
	rootSeen := false
	rootClosed := false
	usedXLink := false
	skipDepth := 0
	inStyle := false

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("malformed SVG XML")
		}

		switch t := tok.(type) {
		case xml.ProcInst, xml.Comment, xml.Directive:
			// Drop XML declarations, <?xml-stylesheet?>, comments and <!DOCTYPE>.
			continue

		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			if !rootSeen || rootClosed {
				if len(bytes.TrimSpace(t)) != 0 {
					return nil, errors.New("unexpected content outside SVG root")
				}
				continue
			}
			if inStyle {
				styleBuf.Write(t)
				continue
			}
			if err := xml.EscapeText(&out, t); err != nil {
				return nil, err
			}

		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if inStyle {
				// Child elements inside <style> are never valid SVG CSS and could
				// otherwise split CharData tokens around CSS keywords.
				skipDepth = 1
				continue
			}
			if rootClosed {
				return nil, errors.New("unexpected element after SVG root")
			}
			localLower := strings.ToLower(t.Name.Local)
			if !rootSeen {
				if localLower != "svg" || (t.Name.Space != "" && t.Name.Space != svgNS) {
					return nil, errors.New("SVG root element must be <svg>")
				}
				rootSeen = true
			} else {
				if len(stack) >= maxSVGDepth {
					return nil, errors.New("SVG nesting too deep")
				}
				if (t.Name.Space != "" && t.Name.Space != svgNS) ||
					blockedSVGElements[localLower] ||
					(animationSVGElements[localLower] && unsafeAnimation(t.Attr)) {
					skipDepth = 1
					continue
				}
			}

			tagName := t.Name.Local
			if len(stack) == 0 {
				tagName = "svg"
			}
			out.WriteByte('<')
			out.WriteString(tagName)
			if len(stack) == 0 {
				out.WriteString(` xmlns="` + svgNS + `"`)
			}

			seenAttrs := make(map[string]bool, len(t.Attr))
			for _, attr := range t.Attr {
				name, val, ok, isXLink := sanitizeSVGAttr(localLower, attr)
				if !ok || seenAttrs[name] {
					continue
				}
				seenAttrs[name] = true
				if isXLink {
					usedXLink = true
				}
				out.WriteByte(' ')
				out.WriteString(name)
				out.WriteString(`="`)
				if err := xml.EscapeText(&out, []byte(val)); err != nil {
					return nil, err
				}
				out.WriteByte('"')
			}
			out.WriteByte('>')
			stack = append(stack, tagName)
			if localLower == "style" {
				inStyle = true
				styleBuf.Reset()
			}

		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if len(stack) == 0 {
				return nil, errors.New("unexpected SVG closing tag")
			}
			tagName := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if strings.EqualFold(tagName, "style") {
				inStyle = false
				if cleaned := sanitizeCSS(styleBuf.String()); cleaned != "" {
					if err := xml.EscapeText(&out, []byte(cleaned)); err != nil {
						return nil, err
					}
				}
				styleBuf.Reset()
			}
			out.WriteString("</")
			out.WriteString(tagName)
			out.WriteByte('>')
			if len(stack) == 0 {
				rootClosed = true
			}
		}
	}

	if !rootSeen || !rootClosed || len(stack) != 0 {
		return nil, errors.New("incomplete SVG document")
	}

	result := out.Bytes()
	if usedXLink {
		const prefix = `<svg xmlns="` + svgNS + `"`
		result = bytes.Replace(result, []byte(prefix), []byte(prefix+` xmlns:xlink="`+xlinkNS+`"`), 1)
	}
	return result, nil
}

func sanitizeSVGAttr(elemLower string, attr xml.Attr) (name, val string, ok, isXLink bool) {
	// Namespace declarations are written canonically on <svg>.
	if attr.Name.Local == "xmlns" || attr.Name.Space == "xmlns" {
		return "", "", false, false
	}

	localLower := strings.ToLower(attr.Name.Local)
	if strings.HasPrefix(localLower, "on") || blockedSVGAttrs[localLower] {
		return "", "", false, false
	}

	switch attr.Name.Space {
	case "", svgNS:
		name = attr.Name.Local
	case xlinkNS, "xlink":
		if localLower != "href" && localLower != "title" {
			return "", "", false, false
		}
		name = "xlink:" + localLower
		isXLink = true
	case xmlNS, "xml":
		if localLower != "space" && localLower != "lang" && localLower != "id" {
			return "", "", false, false
		}
		name = "xml:" + localLower
	default:
		// Drop editor-private and foreign namespace attributes.
		return "", "", false, false
	}

	val = attr.Value
	switch localLower {
	case "href":
		if !isSafeHref(val, elemLower == "a") {
			return "", "", false, false
		}
	case "style":
		val = sanitizeCSS(val)
		if strings.TrimSpace(val) == "" {
			return "", "", false, false
		}
	default:
		if hasUnsafeURI(val) || hasUnsafeCSSURL(val) {
			return "", "", false, false
		}
	}
	return name, val, true, isXLink
}

func unsafeAnimation(attrs []xml.Attr) bool {
	for _, attr := range attrs {
		localLower := strings.ToLower(attr.Name.Local)
		if localLower == "attributename" {
			target := strings.ToLower(strings.TrimSpace(attr.Value))
			if strings.HasPrefix(target, "on") ||
				target == "href" ||
				target == "xlink:href" ||
				target == "src" ||
				target == "style" {
				return true
			}
		}
		if hasUnsafeURI(attr.Value) || hasUnsafeCSSURL(attr.Value) {
			return true
		}
	}
	return false
}

// isSafeHref validates href and xlink:href values: local fragment refs (#id)
// and safe raster data URIs are allowed; http/https links are allowed only on
// <a> elements. Script and HTML/SVG data URIs are always rejected.
func isSafeHref(raw string, allowExternal bool) bool {
	cleaned := compactLower(raw)
	if cleaned == "" {
		return false
	}
	if strings.HasPrefix(cleaned, "#") {
		return true
	}
	if isSafeRasterDataURI(cleaned) {
		return true
	}
	if allowExternal && (strings.HasPrefix(cleaned, "https://") || strings.HasPrefix(cleaned, "http://")) {
		return true
	}
	return false
}

func isSafeRasterDataURI(cleaned string) bool {
	return strings.HasPrefix(cleaned, "data:image/png;") ||
		strings.HasPrefix(cleaned, "data:image/png,") ||
		strings.HasPrefix(cleaned, "data:image/jpeg;") ||
		strings.HasPrefix(cleaned, "data:image/jpeg,") ||
		strings.HasPrefix(cleaned, "data:image/jpg;") ||
		strings.HasPrefix(cleaned, "data:image/jpg,") ||
		strings.HasPrefix(cleaned, "data:image/gif;") ||
		strings.HasPrefix(cleaned, "data:image/gif,") ||
		strings.HasPrefix(cleaned, "data:image/webp;") ||
		strings.HasPrefix(cleaned, "data:image/webp,")
}

func hasUnsafeURI(val string) bool {
	cleaned := compactLower(val)
	return strings.Contains(cleaned, "javascript:") ||
		strings.Contains(cleaned, "vbscript:") ||
		strings.Contains(cleaned, "livescript:") ||
		strings.Contains(cleaned, "data:text/html") ||
		strings.Contains(cleaned, "data:image/svg") ||
		strings.Contains(cleaned, "data:text/javascript") ||
		strings.Contains(cleaned, "data:application/")
}

func stripCSSComments(css string) string {
	css = cssCommentRe.ReplaceAllString(css, "")
	if idx := strings.Index(css, "/*"); idx >= 0 {
		css = css[:idx]
	}
	return css
}

func hasUnsafeCSSURL(val string) bool {
	cleaned := stripCSSComments(val)
	if strings.ContainsRune(cleaned, '\\') && strings.ContainsRune(cleaned, '(') {
		return true
	}
	unsafe := false
	scanCSSURLs(cleaned, func(target string) string {
		if !isSafeHref(target, false) {
			unsafe = true
		}
		return ""
	})
	return unsafe
}

func sanitizeCSS(css string) string {
	css = stripCSSComments(css)
	// Reject CSS backslash escapes (e.g. \69 mport, \75 rl) rather than trying
	// to match every browser escape-decoding quirk.
	if strings.ContainsRune(css, '\\') {
		return ""
	}
	css = cssImportRe.ReplaceAllString(css, "")
	css = cssExpressionRe.ReplaceAllString(css, "none")
	css = scanCSSURLs(css, func(target string) string {
		if isSafeHref(target, false) {
			return ""
		}
		return "none"
	})
	if hasUnsafeURI(css) {
		return ""
	}
	return css
}

// scanCSSURLs finds every CSS url(...) call (balancing nested parentheses and
// quoted strings). When replace returns a non-empty string, that string
// replaces the entire url(...) expression.
func scanCSSURLs(css string, replace func(target string) string) string {
	lower := strings.ToLower(css)
	var b strings.Builder
	i := 0
	for i < len(css) {
		idx := strings.Index(lower[i:], "url")
		if idx < 0 {
			b.WriteString(css[i:])
			break
		}
		start := i + idx
		if start > 0 && isIdentByte(css[start-1]) {
			b.WriteString(css[i : start+3])
			i = start + 3
			continue
		}
		p := start + 3
		for p < len(css) && (css[p] == ' ' || css[p] == '\t' || css[p] == '\r' || css[p] == '\n') {
			p++
		}
		if p >= len(css) || css[p] != '(' {
			b.WriteString(css[i : start+3])
			i = start + 3
			continue
		}
		depth := 1
		q := byte(0)
		j := p + 1
		for j < len(css) && depth > 0 {
			c := css[j]
			if q != 0 {
				if c == '\\' && j+1 < len(css) {
					j += 2
					continue
				}
				if c == q {
					q = 0
				}
			} else {
				switch c {
				case '"', '\'':
					q = c
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			j++
		}
		inner := css[p+1 : j]
		if depth == 0 {
			inner = css[p+1 : j-1]
		}
		target := strings.Trim(strings.TrimSpace(inner), `"'`)
		b.WriteString(css[i:start])
		if repl := replace(target); repl != "" {
			b.WriteString(repl)
		} else {
			b.WriteString(css[start:j])
		}
		i = j
	}
	return b.String()
}

func isIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
}

// compactLower removes ASCII control characters and whitespace and lowercases
// the string so obfuscated URI schemes like "java\tscript:" cannot slip past.
func compactLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}
