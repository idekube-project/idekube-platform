package apiserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

const (
	headerForwarded       = "Forwarded"
	headerXForwardedHost  = "X-Forwarded-Host"
	headerXForwardedFor   = "X-Forwarded-For"
	forwardedParamHost    = "host"
	forwardedParamFor     = "for"
	forwardedUnknownValue = "unknown"
)

// TrustedProxyHeader is the header family that trusted proxies set; the other family is ignored, because a proxy
// passes a client's headers of the family it does not write through unchanged.
type TrustedProxyHeader int

const (
	// TrustedProxyHeaderXForwarded is X-Forwarded-Host and X-Forwarded-For.
	TrustedProxyHeaderXForwarded TrustedProxyHeader = iota + 1
	// TrustedProxyHeaderForwarded is the standard Forwarded header.
	TrustedProxyHeaderForwarded
)

func (h TrustedProxyHeader) valid() bool {
	return h == TrustedProxyHeaderXForwarded || h == TrustedProxyHeaderForwarded
}

type forwarded struct {
	standard, xHost, xFor []string
}

func forwardedHeaders(header http.Header) forwarded {
	return forwarded{
		standard: header.Values(headerForwarded),
		xHost:    header.Values(headerXForwardedHost),
		xFor:     header.Values(headerXForwardedFor),
	}
}

func (f forwarded) hasHost() bool {
	if len(f.xHost) > 0 {
		return true
	}
	for _, value := range f.standard {
		if strings.Contains(strings.ToLower(value), forwardedParamHost+"=") {
			return true
		}
	}
	return false
}

// last returns the host and client address that the immediate (trusted) proxy appended to the headers of family:
// the last element, because earlier elements were supplied by hops that are not trusted.
func (f forwarded) last(family TrustedProxyHeader) (host, clientIP string, err error) {
	switch family {
	case TrustedProxyHeaderForwarded:
		if host, clientIP, err = f.lastStandard(); err != nil {
			return "", "", err
		}
	case TrustedProxyHeaderXForwarded:
		if host, err = lastListValue(f.xHost); err != nil {
			return "", "", fmt.Errorf("x-forwarded-host: %w", err)
		}
		if clientIP, err = lastListValue(f.xFor); err != nil {
			return "", "", fmt.Errorf("x-forwarded-for: %w", err)
		}
	default:
		return "", "", fmt.Errorf("unknown trusted proxy header family %d", family)
	}
	if host != "" && !validHost(host) {
		return "", "", fmt.Errorf("forwarded host %q is not a valid host", host)
	}
	clientIP, err = forwardedClientIP(clientIP)
	if err != nil {
		return "", "", err
	}
	return host, clientIP, nil
}

func (f forwarded) lastStandard() (host, clientIP string, err error) {
	if len(f.standard) == 0 {
		return "", "", nil
	}
	elements, err := splitOutsideQuotes(strings.Join(f.standard, ","), ',')
	if err != nil {
		return "", "", fmt.Errorf("forwarded: %w", err)
	}
	params, err := forwardedParams(elements[len(elements)-1])
	if err != nil {
		return "", "", err
	}
	return params[forwardedParamHost], params[forwardedParamFor], nil
}

func forwardedParams(element string) (map[string]string, error) {
	pairs, err := splitOutsideQuotes(element, ';')
	if err != nil {
		return nil, fmt.Errorf("forwarded: %w", err)
	}
	params := map[string]string{}
	for _, pair := range pairs {
		name, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("forwarded: malformed pair %q", pair)
		}
		if strings.HasPrefix(value, `"`) {
			if len(value) < 2 || !strings.HasSuffix(value, `"`) {
				return nil, fmt.Errorf("forwarded: unterminated quoted value %q", value)
			}
			value = strings.ReplaceAll(value[1:len(value)-1], `\"`, `"`)
		}
		params[strings.ToLower(name)] = value
	}
	return params, nil
}

func splitOutsideQuotes(s string, sep byte) ([]string, error) {
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quoted:
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == sep && !quoted:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	if quoted {
		return nil, errors.New("unterminated quoted string")
	}
	return append(parts, s[start:]), nil
}

func lastListValue(values []string) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	items := strings.Split(strings.Join(values, ","), ",")
	last := strings.TrimSpace(items[len(items)-1])
	if last == "" {
		return "", errors.New("empty last element")
	}
	return last, nil
}

// forwardedClientIP accepts an IP, an IP with a port, or a bracketed IPv6 address; "unknown" and obfuscated
// identifiers yield "".
func forwardedClientIP(value string) (string, error) {
	if value == "" || strings.EqualFold(value, forwardedUnknownValue) || strings.HasPrefix(value, "_") {
		return "", nil
	}
	if addrPort, err := netip.ParseAddrPort(value); err == nil {
		return addrPort.Addr().Unmap().String(), nil
	}
	if addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")); err == nil {
		return addr.Unmap().String(), nil
	}
	return "", fmt.Errorf("forwarded client address %q is not an IP address", value)
}

// validHost accepts the characters of an RFC 3986 host (reg-name or IP literal) with an optional port.
func validHost(host string) bool {
	if host == "" {
		return false
	}
	return !strings.ContainsFunc(host, func(c rune) bool {
		return !isASCIIAlphanumeric(c) && !strings.ContainsRune("-._~!$&'()*+,;=:[]%", c)
	})
}

func isASCIIAlphanumeric(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
