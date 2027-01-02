package task

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The messages recorded from the desktop app's own builder, before Go wrote them.
func TestAMessageIsTheRecordedOne(t *testing.T) {
	data, err := os.ReadFile("../../../../../../tests/fixtures/chatgpt-prompt-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Attachment []struct {
			Attachments []struct {
				Name     string
				MimeType string
				Bytes    int64
			}
			Text string
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases.Attachment) != 3 {
		t.Fatal(len(cases.Attachment), err)
	}
	for _, row := range cases.Attachment {
		var files []File
		for _, held := range row.Attachments {
			files = append(files, File{
				Name:   held.Name,
				MIME:   held.MimeType,
				Bytes:  held.Bytes,
				SHA256: "digest",
				Path:   "/private/copy",
			})
		}
		got := Compose(files)
		if got != row.Text {
			t.Errorf("got %q, want %q", got, row.Text)
		}
		if strings.Contains(got, "/private/") || strings.Contains(got, "digest") {
			t.Error("the message names a copy")
		}
	}
}
