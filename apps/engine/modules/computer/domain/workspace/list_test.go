package workspace

import (
	"strconv"
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	valid := [][]string{nil, {}, {"a", "b/", "🌊"}, {strings.Repeat("a", 255) + "/"}, {strings.Repeat("🌊", 63) + "abc"}}
	for _, entries := range valid {
		if !Names(entries) {
			t.Errorf("refused %q", entries)
		}
	}
	invalid := [][]string{
		{""}, {"/"}, {"a", "a/"}, {"a/", "a/"}, {".."}, {"."}, {"../"}, {"a//"}, {"a//b"}, {"a", "a"}, {"a/", "a"}, {"a/b"},
		{"a\\b"}, {"a\x00"}, {"a\n"}, {"\x7f"}, {"\xff"},
		{strings.Repeat("a", 256)}, {strings.Repeat("🌊", 64)},
	}
	for _, entries := range invalid {
		if Names(entries) {
			t.Errorf("accepted %q", entries)
		}
	}
	entries := make([]string, 501)
	for i := range entries {
		entries[i] = strconv.Itoa(i)
	}
	if !Names(entries[:500]) || Names(entries) {
		t.Fatal("wrong listing limit")
	}
}
