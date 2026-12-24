package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

const one = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

var (
	background = context.Background()
	shared     = operation.Journal{}
	deep       = operation.Journal{Attempt: one}
	made       = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func in(phase operation.Phase) operation.Record {
	return operation.Record{ID: one, Kind: operation.Readonly, Phase: phase, Created: made, Updated: made}
}

// ledger is a repository over a state directory that does not exist yet.
func ledger(t *testing.T) (*Repository, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "farol-state")
	r, err := New(state)
	must(t, err)
	return r, state
}

func path(state string, journal operation.Journal) string {
	if journal.Deep() {
		return filepath.Join(state, "deep-test-"+journal.Attempt+".json")
	}
	return filepath.Join(state, "chatgpt-task-journal", "chatgpt-task-journal.json")
}

// stored is the file of a journal, "" for none.
func stored(t *testing.T, state string, journal operation.Journal) string {
	t.Helper()
	data, err := os.ReadFile(path(state, journal))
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

func TestTheTwoJournalsLieWhereTypeScriptKeepsThem(t *testing.T) {
	r, state := ledger(t)
	for journal, directory := range map[operation.Journal]string{
		shared: filepath.Join(state, "chatgpt-task-journal"),
		deep:   state,
	} {
		// Reading makes the directory, as the TypeScript journal does.
		if record, found, err := r.Load(background, journal); found || err != nil || record != (operation.Record{}) {
			t.Fatal(found, err)
		}
		if info, err := os.Lstat(directory); err != nil || info.Mode() != os.ModeDir|0o700 {
			t.Fatal(directory, err)
		}
		record := in(operation.Intended)
		must(t, r.Save(background, journal, record, nil))
		if info, err := os.Lstat(path(state, journal)); err != nil || info.Mode() != 0o600 {
			t.Fatal(err)
		}
		if got := stored(t, state, journal); got != spelled(t, record) {
			t.Fatal(got)
		}
		back, found, err := r.Load(background, journal)
		if !found || err != nil || back != record {
			t.Fatal(back, found, err)
		}
		must(t, r.Persist(background, journal))
	}
}

func TestAJournalThatCannotBeNamedIsRefused(t *testing.T) {
	r, state := ledger(t)
	bad := operation.Journal{Attempt: "../escape"}
	if _, _, err := r.Load(background, bad); !errors.Is(err, repo.ErrOperationUnreadable) || !errors.Is(err, errJournal) {
		t.Fatal(err)
	}
	if err := r.Save(background, bad, in(operation.Prepared), nil); !errors.Is(err, repo.ErrOperationUnsaved) {
		t.Fatal(err)
	}
	if err := r.Persist(background, bad); !errors.Is(err, repo.ErrOperationUnknown) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// An attempt holds its own read-only operation and no other, whichever way it
// came there.
func TestAnAttemptOfAnotherOperationIsCorrupt(t *testing.T) {
	r, state := ledger(t)
	foreign, attachment := in(operation.Prepared), in(operation.Prepared)
	foreign.ID = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
	attachment.Kind = operation.Attachment
	for name, record := range map[string]operation.Record{"another operation": foreign, "an attachment": attachment} {
		must(t, os.MkdirAll(state, 0o700))
		must(t, os.WriteFile(path(state, deep), []byte(spelled(t, record)), 0o600))
		if _, found, err := r.Load(background, deep); found || !errors.Is(err, repo.ErrOperationCorrupt) {
			t.Error(name, err)
		}
		if err := r.Save(background, deep, record, nil); !errors.Is(err, repo.ErrOperationUnsaved) {
			t.Error(name, err)
		}
		// The shared journal holds either.
		must(t, r.Save(background, shared, record, nil))
	}
}

func TestPersistIsUnknownWhenThereIsNothingToSync(t *testing.T) {
	r, _ := ledger(t)
	if err := r.Persist(background, shared); !errors.Is(err, repo.ErrOperationUnknown) {
		t.Fatal(err)
	}
}

func TestPersistIsUnknownWhenAStepFails(t *testing.T) {
	full := errors.New("full")
	for _, step := range []string{"named", "flush", "sync"} {
		r, _ := ledger(t)
		must(t, r.Save(background, shared, in(operation.Intended), nil))
		fault(r, step, func() error { return full })
		if err := r.Persist(background, shared); !errors.Is(err, repo.ErrOperationUnknown) || !errors.Is(err, full) {
			t.Error(step, err)
		}
	}
}

func TestACallerThatGaveUpTouchesNothing(t *testing.T) {
	r, state := ledger(t)
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, _, err := r.Load(gone, shared); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := r.Save(gone, shared, in(operation.Prepared), nil); !errors.Is(err, repo.ErrOperationUnsaved) {
		t.Fatal(err)
	}
	if _, err := r.History(gone); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
