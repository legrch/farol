package journal

import (
	"strings"
	"unicode/utf8"
)

// CanonicalPath is lexical only. The native adapter must still open EVERY path
// component without following links and recheck its descriptor chain.
func CanonicalPath(value string) bool {
	if !utf8.ValidString(value) || len(value) < 2 || len(value) > 4096 ||
		!strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") || strings.Contains(value, "\\") {
		return false
	}
	parts := strings.Split(value[1:], "/")
	if len(parts) > 256 {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return false
		}
		for _, c := range part {
			if c < 32 || c == 127 {
				return false
			}
		}
	}
	return true
}
