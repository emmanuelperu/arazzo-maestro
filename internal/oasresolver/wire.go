package oasresolver

import (
	"fmt"
	"strings"
	"unicode"
)

// EscapePath percent-encodes the characters of literal path text that
// would split a request line or start a query or a fragment: controls,
// space, '#' and '?'. The rest is left to the caller's own escaping.
func EscapePath(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '#' || r == '?' || unicode.IsControl(r) {
			for _, c := range []byte(string(r)) {
				fmt.Fprintf(&b, "%%%02X", c)
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// HeaderProblem returns why a header cannot be sent as written, or "": a
// name must be an RFC 9110 token (section 5.6.2) and a value holds no CR,
// LF or NUL (section 5.5).
func HeaderProblem(name, value string) string {
	if name == "" || strings.ContainsFunc(name, func(r rune) bool { return !isTokenChar(r) }) {
		return "the name is not an HTTP token (RFC 9110 section 5.6.2)"
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return "the value holds CR, LF or NUL (RFC 9110 section 5.5)"
	}
	return ""
}

func isTokenChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)
}
