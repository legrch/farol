package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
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

// A path is as long as the file system makes it, and longer than a wire word.
func TestALongMultibytePathIsCopied(t *testing.T) {
	h := started(t, private(t))
	name := strings.Repeat("\u0416", 100)
	folder := filepath.Join(t.TempDir(), name, name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "note.txt")
	if err := os.WriteFile(path, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(path) <= 400 {
		t.Fatal(len(path))
	}
	var answer wire.ChatTaskPrepared
	h.ok("chat.task.prepare", preparation(one, path), "ChatTaskPrepared", &answer)
	if len(answer.Files) != 1 || answer.Files[0].Name != "note.txt" {
		t.Fatal(answer)
	}
}

// Only a preparation may wait for a disk, and it keeps no other method waiting.
func TestOnlyAPreparationIsConcurrent(t *testing.T) {
	for name, method := range started(t, private(t)).methods {
		if method.Concurrent != (name == "chat.task.prepare") {
			t.Fatal(name, method.Concurrent)
		}
	}
}

// The preview the desktop still shows keeps its place; one it names no more is
// given up with its copies and record.
func TestAPreparationNamesWhatTheDesktopStillShows(t *testing.T) {
	h := started(t, private(t))
	first := h.prepared(one)
	next := preparation(other, picked(t, "x"))
	h.failed("chat.task.prepare", `{"shownId":"`+one+`",`+next[1:], "refused", "CHATGPT_ATTACHMENT_PREVIEW_PENDING")
	var answer wire.ChatTaskPrepared
	h.ok("chat.task.prepare", next, "ChatTaskPrepared", &answer)
	if _, err := os.Lstat(first.Files[0].StagedPath); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if held := h.record(); held.ID != other || held.Phase != "prepared" {
		t.Fatal(held)
	}
}
