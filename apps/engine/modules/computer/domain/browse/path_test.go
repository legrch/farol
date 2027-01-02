package browse

import (
	"strings"
	"testing"
)

func TestRelativePathsStayInsideTheFolder(t *testing.T) {
	deep := strings.TrimSuffix(strings.Repeat("a/", 256), "/")
	wide := strings.TrimSuffix(strings.Repeat(strings.Repeat("x", 255)+"/", 16), "/")
	for _, tc := range []struct {
		path string
		want bool
	}{
		{".", true}, {"a", true}, {"a/b", true}, {"", false}, {"/a", false}, {"a/", false}, {"a//b", false},
		{"..", false}, {"a/..", false}, {"a/./b", false}, {"a\\b", false}, {"\xff", false},
		{"a\x00", false}, {"a\nb", false}, {"a\tb", false}, {"a\x7f", false}, {"\U0001F30A", true},
		{strings.Repeat("x", 255), true}, {strings.Repeat("x", 256), false}, {strings.Repeat("é", 128), false},
		{deep, true}, {deep + "/a", false}, {wide, true}, {wide + "/a", false}, {wide + "a", false},
	} {
		if got := Relative(tc.path); got != tc.want {
			t.Errorf("%d bytes %.20q: %v", len(tc.path), tc.path, got)
		}
	}
	if len(wide) != 4095 || !Relative(wide[:len(wide)-2]+"/a") {
		t.Fatal("the fixture left the byte bound", len(wide))
	}
}

func TestJoinNamesAPathUnderItsRoot(t *testing.T) {
	for _, tc := range []struct {
		root     string
		relative string
		want     string
	}{
		{"/work", ".", "/work"},
		{"/work", "a/b", "/work/a/b"},
	} {
		if got := Join(tc.root, tc.relative); got != tc.want {
			t.Error(tc.root, tc.relative, got)
		}
	}
}
