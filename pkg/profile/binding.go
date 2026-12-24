package profile

import (
	"path/filepath"
	"strconv"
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

// ParseBinding parses the selected-profile flags every inherited-host inspection
// and recovery command takes: exactly --profile, --profile-root,
// --profile-device, --profile-inode and --expected-build, each once, in any
// order, each with a non-empty value. Device and inode are canonical decimals,
// the expected build must equal buildID, and the result must be a valid
// profile binding. It performs no IO; ok is false on any other input.
func ParseBinding(args []string, buildID string) (Binding, bool) {
	values := make(map[string]string)
	if len(args) != 10 {
		return Binding{}, false
	}
	for i := 0; i < len(args); i += 2 {
		name := args[i]
		if values[name] != "" || args[i+1] == "" {
			return Binding{}, false
		}
		switch name {
		case "--profile", "--profile-root", "--profile-device", "--profile-inode", "--expected-build":
			values[name] = args[i+1]
		default:
			return Binding{}, false
		}
	}
	device, de := strconv.ParseUint(values["--profile-device"], 10, 64)
	inode, ie := strconv.ParseUint(values["--profile-inode"], 10, 64)
	b := Binding{ProfileID: values["--profile"], Root: values["--profile-root"], Device: device, Inode: inode}
	return b, de == nil && ie == nil && strconv.FormatUint(device, 10) == values["--profile-device"] && strconv.FormatUint(inode, 10) == values["--profile-inode"] && values["--expected-build"] == buildID && ValidBinding(b)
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
