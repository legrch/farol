package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

const one = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

var (
	background = context.Background()
	made       = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func in(phase operation.Phase) operation.Record {
	return operation.Record{
		ID:      one,
		Kind:    operation.Readonly,
		Phase:   phase,
		Created: made,
		Updated: made,
	}
}

// ledger is a repository over a state directory that does not exist yet.
func ledger(t *testing.T) (*Repo, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "farol-state")
	r, err := New(state)
	must(t, err)
	return r, state
}

func path(state string) string {
	return filepath.Join(state, "chatgpt-task-journal", "chatgpt-task-journal.json")
}

// stored is the file of the journal, "" for none.
func stored(t *testing.T, state string) string {
	t.Helper()
	data, err := os.ReadFile(path(state))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	must(t, err)
	return string(data)
}

func spelled(t *testing.T, record operation.Record) string {
	t.Helper()
	data, err := encode(record)
	must(t, err)
	return string(data)
}

func TestNewNeedsACleanAbsoluteDirectoryAndTouchesNothing(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "farol-state")
	for _, refused := range []string{"", "farol-state", directory + "/", directory + "/../other"} {
		if r, err := New(refused); r != nil || !errors.Is(err, ErrDirectory) {
			t.Error(refused, err)
		}
	}
	_, err := New(directory)
	must(t, err)
	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the disk", err)
	}
}

func TestTheJournalLiesWhereTypeScriptKeepsIt(t *testing.T) {
	r, state := ledger(t)
	directory := filepath.Join(state, "chatgpt-task-journal")
	// Reading makes the directory, as the TypeScript journal does.
	if record, err := r.FindOperation(background); record != nil || err != nil {
		t.Fatal(record, err)
	}
	if info, err := os.Lstat(directory); err != nil || info.Mode() != os.ModeDir|0o700 {
		t.Fatal(directory, err)
	}
	record := in(operation.Intended)
	must(t, r.SaveOperation(background, repoport.SaveOperationParams{
		Next: record,
		Hold: nil,
	}))
	if info, err := os.Lstat(path(state)); err != nil || info.Mode() != 0o600 {
		t.Fatal(err)
	}
	if got := stored(t, state); got != spelled(t, record) {
		t.Fatal(got)
	}
	back, err := r.FindOperation(background)
	found := back != nil
	if !found || err != nil || *back != record {
		t.Fatal(back, found, err)
	}
	must(t, r.PersistOperation(background))
}

// A profile may still hold the journals of an earlier build's attempts. They are
// left unread and are never deleted.
func TestTheFilesOfEarlierAttemptsAreLeftAsTheyAre(t *testing.T) {
	r, state := ledger(t)
	old := filepath.Join(state, "deep-test-"+one+".json")
	must(t, os.MkdirAll(state, 0o700))
	must(t, os.WriteFile(old, []byte("not a journal"), 0o600))
	if storedRecord, err := r.FindOperation(background); storedRecord != nil || err != nil {
		t.Fatal(storedRecord, err)
	}
	must(t, r.SaveOperation(background, repoport.SaveOperationParams{
		Next: in(operation.Intended),
		Hold: nil,
	}))
	must(t, r.PersistOperation(background))
	if data, err := os.ReadFile(old); err != nil || string(data) != "not a journal" {
		t.Fatal(string(data), err)
	}
}

func TestPersistIsUnknownWhenThereIsNothingToSync(t *testing.T) {
	r, _ := ledger(t)
	if err := r.PersistOperation(background); !errors.Is(err, repoport.ErrOperationUnknown) {
		t.Fatal(err)
	}
}

func TestPersistIsUnknownWhenAStepFails(t *testing.T) {
	full := errors.New("full")
	for _, step := range []string{"named", "flush", "sync"} {
		r, _ := ledger(t)
		must(t, r.SaveOperation(background, repoport.SaveOperationParams{
			Next: in(operation.Intended),
			Hold: nil,
		}))
		fault(r, step, func() error { return full })
		if err := r.PersistOperation(background); !errors.Is(err, repoport.ErrOperationUnknown) || !errors.Is(err, full) {
			t.Error(step, err)
		}
	}
}

func TestACallerThatGaveUpTouchesNothing(t *testing.T) {
	r, state := ledger(t)
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, err := r.FindOperation(gone); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := r.SaveOperation(gone, repoport.SaveOperationParams{
		Next: in(operation.Prepared),
		Hold: nil,
	}); !errors.Is(err, repoport.ErrOperationUnsaved) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
