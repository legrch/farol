package walk

import (
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Native request roots and approved ancestors require a named component,
// matching the TS adapter and safe_open.py. Pure authority accepts "/" for
// scope algebra; that alone does not establish native execution capability.
func Components(value string, absolute, allowRoot bool) ([]string, error) {
	if allowRoot && value == "." && !absolute {
		return nil, nil
	}
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > 4096 || strings.Contains(value, "\\") || strings.HasSuffix(value, "/") || strings.HasPrefix(value, "/") != absolute {
		return nil, Refusal("WORKSPACE_INVALID_REQUEST")
	}
	if absolute {
		value = value[1:]
	}
	parts := strings.Split(value, "/")
	if len(parts) > 256 {
		return nil, Refusal("WORKSPACE_INVALID_REQUEST")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return nil, Refusal("WORKSPACE_INVALID_REQUEST")
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return nil, Refusal("WORKSPACE_INVALID_REQUEST")
			}
		}
	}
	return parts, nil
}

// Under reports that value is prefix or lies below it.
func Under(prefix, value []string) bool {
	return authority.ComparableWithin("/"+strings.Join(prefix, "/"), "/"+strings.Join(value, "/"))
}
