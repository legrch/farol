package task

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAPreparationCopiesAndRecords(t *testing.T) {
	h := started(t, private(t))
	answer := h.prepared(one)
	if len(answer.Files) != 1 {
		t.Fatal(answer)
	}
	file := answer.Files[0]
	want := filepath.Join(h.state, "attachment-staging", one, "note.txt")
	if file.Name != "note.txt" || file.MimeType != "text/plain" || file.Bytes != "7" || file.StagedPath != want {
		t.Fatal(file)
	}
	if held := h.record(); held.ID != one || held.Kind != "attachment" || held.Phase != "prepared" {
		t.Fatal(held)
	}
	expires, err := time.Parse(time.RFC3339, answer.ExpiresAt)
	if left := time.Until(expires); err != nil || left < 9*time.Minute || left > 10*time.Minute {
		t.Fatal(answer.ExpiresAt, err)
	}
}

func TestAFileThatMayNotBeAttachedWritesNothing(t *testing.T) {
	h := started(t, private(t))
	h.failed("chat.task.prepare", preparation(one, picked(t, "a\x00b")), "refused", "CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED")
	if _, err := os.Lstat(filepath.Join(h.state, "attachment-staging", one)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if held := h.record(); held.ID != "" {
		t.Fatal(held)
	}
}
