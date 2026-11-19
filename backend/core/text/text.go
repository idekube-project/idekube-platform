// Package text shapes strings for where they are kept.
package text

import "strings"

// Clip keeps the first n characters of s as valid UTF-8, for a column of n
// characters: PostgreSQL counts characters, and refuses invalid UTF-8.
func Clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
