package browse

import (
	"strings"
	"unicode/utf8"
)

// Relative reports a path that names the approved folder itself, ".", or
// something inside it.
func Relative(v string) bool {
	if v == "." {
		return true
	}
	if v == "" || !utf8.ValidString(v) || len(v) > 4096 || strings.Contains(v, "\\") {
		return false
	}
	parts := strings.Split(v, "/")
	if len(parts) > 256 {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || len(p) > 255 {
			return false
		}
		for _, r := range p {
			if r < 32 || r == 127 {
				return false
			}
		}
	}
	return true
}

// Join is the path of relative under root.
func Join(root, relative string) string {
	if relative == "." {
		return root
	}
	return root + "/" + relative
}
