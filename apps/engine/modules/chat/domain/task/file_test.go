package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestASelectionIsOneToFourDistinctFiles(t *testing.T) {
	if Selection([]string{"/a"}) != nil || Selection([]string{"/a", "/b", "/c", "/d"}) != nil {
		t.Fatal("refused")
	}
	for _, paths := range [][]string{nil, {"/a", "/b", "/c", "/d", "/e"}, {"/a", "/b", "/a"}} {
		if Selection(paths) != domain.ErrAttachmentSelection {
			t.Error(paths)
		}
	}
}

func TestTheTypeOfAFile(t *testing.T) {
	for _, row := range []struct {
		name string
		data string
		want string
	}{
		{"a.bin", "\x89PNG\r\n\x1a\nrest", "image/png"},
		{"a.txt", "\xff\xd8\xffx", "image/jpeg"},
		{"a", "RIFF0000WEBP", "image/webp"},
		{"a", "%PDF-1.7", "application/pdf"},
		{"a.TXT", "text", "text/plain"},
		{"a.md", "# x", "text/markdown"},
		{"a.markdown", "x", "text/markdown"},
		{"..txt", "x", "text/plain"},
		{"a.json", "{}", ""},
		{".txt", "x", ""},
		{"a.txt", "a\x00b", ""},
		{"a.md", "\xff\xfe", ""},
		{"a", "RIFF0000WAVE", ""},
	} {
		got, err := MIME(row.name, []byte(row.data))
		if got != row.want || (row.want == "") != errors.Is(err, domain.ErrAttachmentType) {
			t.Error(row.name, row.data, got, err)
		}
	}
}
