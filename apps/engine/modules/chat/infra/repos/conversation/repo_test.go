//go:build darwin || linux

package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

const operation = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"

// opened is a repository over a state directory that does not exist yet.
func opened(t *testing.T) *Repo {
	t.Helper()
	r, err := New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// records is where the repository keeps its file.
func records(r *Repo) string { return filepath.Join(r.state, "chatgpt-conversation") }

func made(t *testing.T, address string) conversation.Record {
	t.Helper()
	record, ok := conversation.NewRecord(operation, &address, time.Unix(1, 0))
	if !ok {
		t.Fatal("no record for", address)
	}
	return record
}

type table struct {
	Saves []struct {
		Name        string
		Address     *string
		At          time.Time
		OperationID string `json:"operationId"`
		File        *string
	}
	Loads []struct {
		Name   string
		Text   string
		Mode   string
		Kind   string
		Code   *string
		Record *struct {
			Schema          int
			State           string
			OperationID     string
			ConversationURL *string `json:"conversationUrl"`
			Reason          *string
			UpdatedAt       *string
		}
	}
}

// rows reads what the TypeScript store wrote and answered.
func rows(t *testing.T) table {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/retained-conversation-records.json")
	if err != nil {
		t.Fatal(err)
	}
	var all table
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Saves) == 0 || len(all.Loads) == 0 {
		t.Fatal("no rows")
	}
	return all
}

func content(t *testing.T, r *Repo) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(records(r), name))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func names(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, entry := range entries {
		found = append(found, entry.Name())
	}
	return found
}

func TestNew(t *testing.T) {
	for _, root := range []string{"", "relative", "/a/", "/a/../b"} {
		if r, err := New(root); r != nil || !errors.Is(err, ErrOptions) {
			t.Errorf("New(%q) = %v, %v", root, r, err)
		}
	}
}

// What one start saves, the next one reads; a clear leaves nothing to read.
func TestRepositoryKeepsOneRecordAcrossStarts(t *testing.T) {
	ctx := context.Background()
	r := opened(t)
	if record, err := r.FindSavedConversation(ctx); record != nil || err != nil {
		t.Fatal(record, err)
	}
	want := made(t, "https://chatgpt.com/c/12345678")
	if answer := r.SaveConversation(ctx, want); answer != "written" {
		t.Fatal(answer)
	}
	restarted, err := New(r.state)
	if err != nil {
		t.Fatal(err)
	}
	if record, err := restarted.FindSavedConversation(ctx); err != nil || record == nil || *record != want {
		t.Fatal(record, err)
	}
	for path, mode := range map[string]os.FileMode{
		records(r):                      0o700,
		filepath.Join(records(r), name): 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Error(path, info.Mode(), err)
		}
	}
	if answer := restarted.DeleteConversation(ctx); answer != "written" {
		t.Fatal(answer)
	}
	if record, err := r.FindSavedConversation(ctx); record != nil || err != nil || len(names(t, records(r))) != 0 {
		t.Fatal(record, err, names(t, records(r)))
	}
	if answer := r.DeleteConversation(ctx); answer != "written" {
		t.Fatal("clearing nothing:", answer)
	}
}
