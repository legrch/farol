package source

import (
	"strings"
	"testing"
)

func TestClosedKeysAndSettingsUTF16Lengths(t *testing.T) {
	if closed(map[string]any{
		"device":       "1",
		"inode":        "2",
		"device inode": true,
	}, "device inode", "") {
		t.Fatal("accepted joined unknown key")
	}
	for _, tc := range []struct {
		s  string
		ok bool
	}{{strings.Repeat("é", 160), true}, {strings.Repeat("😀", 80), true}, {strings.Repeat("😀", 81), false}, {"", false}, {string([]byte{0xff}), false}} {
		if nonempty(tc.s, 160) != tc.ok {
			t.Fatal("Settings string length mismatch")
		}
	}
}
