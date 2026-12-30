package profile

import (
	"strings"
	"testing"
)

func TestProfileBindingParsing(t *testing.T) {
	_, binding := newProfileDouble()
	for _, id := range []string{"A", "profile-1._:/Z", strings.Repeat("a", 120)} {
		candidate := binding
		candidate.ProfileID = id
		if !ValidBinding(candidate) {
			t.Fatalf("canonical exact ID rejected: %q", id)
		}
	}
	for _, id := range []string{"", ".profile", "_profile", " profile", "profile ", "é", "a\x00b", "a\\b", strings.Repeat("a", 121), strings.Repeat("a", 128)} {
		candidate := binding
		candidate.ProfileID = id
		d, _ := newProfileDouble()
		q, err := qualify(candidate, d)
		if q != nil || len(d.opened) != 0 {
			t.Fatal("invalid ID performed IO")
		}
		requireProfileFailure(t, err, Invalid)
	}
	for _, path := range []string{"", "/", "profiles/selected", "/profiles//selected", "/profiles/./selected", "/profiles/../selected", "/profiles/selected/", "/profiles/\x00selected", "/profiles/\nselected", "/" + strings.Repeat("a", 256), "/" + string([]byte{255}), "/" + strings.Repeat("a/", 2048) + "a"} {
		candidate := binding
		candidate.Root = path
		d, _ := newProfileDouble()
		q, err := qualify(candidate, d)
		if q != nil || len(d.opened) != 0 {
			t.Fatal("invalid path performed IO")
		}
		requireProfileFailure(t, err, Invalid)
	}
	for _, field := range []string{"device", "inode"} {
		candidate := binding
		if field == "device" {
			candidate.Device = 0
		} else {
			candidate.Inode = 0
		}
		d, _ := newProfileDouble()
		_, err := qualify(candidate, d)
		requireProfileFailure(t, err, Invalid)
		if len(d.opened) != 0 {
			t.Fatal("missing trusted identity performed IO")
		}
	}
}
