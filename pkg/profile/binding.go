package profile

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Binding is supplied by the trusted launcher for ONE already selected
// existing physical profile. It is not request data, discovery or approval.
// Device/Inode identify that exact root across backend incarnations.
type Binding struct {
	ProfileID string
	Root      string
	Device    uint64
	Inode     uint64
}

// ValidBinding reports whether b is a well-formed trusted binding. It performs
// no IO.
func ValidBinding(b Binding) bool {
	return ValidID(b.ProfileID) && ValidPath(b.Root) && b.Device != 0 && b.Inode != 0
}

// ValidID reports whether id is in the canonical profile ID alphabet.
func ValidID(id string) bool {
	// Canonical wire alphabet, intersected with both current state owners' 120
	// byte bound. IDs are opaque and compared literally; no alias normalization.
	if len(id) < 1 || len(id) > 120 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		alphanumeric := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alphanumeric && (i == 0 || !strings.ContainsRune("._:/-", rune(c))) {
			return false
		}
	}
	return true
}

// ValidPath reports whether path is an absolute, clean, bounded path without
// control characters.
func ValidPath(path string) bool {
	if len(path) <= 1 || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	for _, component := range strings.Split(path[1:], "/") {
		if len(component) == 0 || len(component) > 255 {
			return false
		}
		for _, c := range component {
			if c < 32 || c == 127 {
				return false
			}
		}
	}
	return true
}
