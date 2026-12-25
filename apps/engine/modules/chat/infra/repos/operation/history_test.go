package operation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func attempt(n int) operation.Journal {
	return operation.Journal{Attempt: fmt.Sprintf("00000000-0000-4000-8000-%012d", n)}
}

// kept writes a history of n attempts and returns its state directory.
func kept(t *testing.T, n int) (*Repository, string) {
	t.Helper()
	r, state := ledger(t)
	for i := n; i > 0; i-- {
		record := in(operation.Prepared)
		record.ID = attempt(i).Attempt
		must(t, r.Save(background, attempt(i), record, nil))
	}
	return r, state
}

func TestHistoryReadsEveryAttemptInTheOrderOfTheNames(t *testing.T) {
	r, state := ledger(t)
	if history, err := r.History(background); err != nil || history.Records != nil || history.Bytes != 0 {
		t.Fatal(history, err)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading the history made the directory", err)
	}
	r, state = kept(t, 3)
	// The shared journal, a stray temporary file and other files are no attempts.
	must(t, r.Save(background, shared, in(operation.Prepared), nil))
	must(t, os.WriteFile(filepath.Join(state, ".deep-test-x.json.1.tmp"), []byte("x"), 0o600))
	must(t, os.WriteFile(filepath.Join(state, "config.json"), []byte("x"), 0o600))
	history, err := r.History(background)
	must(t, err)
	size := int64(0)
	for i, record := range history.Records {
		if record.ID != attempt(i+1).Attempt {
			t.Fatal(i, record.ID)
		}
		size += int64(len(spelled(t, record)))
	}
	if len(history.Records) != 3 || history.Bytes != size {
		t.Fatal(history)
	}
}

func TestOneBadAttemptRefusesTheHistory(t *testing.T) {
	name := "deep-test-" + attempt(1).Attempt + ".json"
	for label, c := range map[string]struct {
		spoil func(t *testing.T, state string)
		want  error
	}{
		"a name that is no attempt": {func(t *testing.T, state string) {
			must(t, os.WriteFile(filepath.Join(state, "deep-test-x.json"), nil, 0o600))
		}, repo.ErrOperationCorrupt},
		"a name with another ending": {func(t *testing.T, state string) {
			must(t, os.WriteFile(filepath.Join(state, name+".old"), nil, 0o600))
		}, repo.ErrOperationCorrupt},
		"corrupt": {func(t *testing.T, state string) {
			must(t, os.WriteFile(filepath.Join(state, name), []byte("{}"), 0o600))
		}, repo.ErrOperationCorrupt},
		"another operation's record": {func(t *testing.T, state string) {
			other := filepath.Join(state, "deep-test-"+attempt(2).Attempt+".json")
			data, err := os.ReadFile(other)
			must(t, err)
			must(t, os.WriteFile(filepath.Join(state, name), data, 0o600))
		}, repo.ErrOperationCorrupt},
		"too large": {func(t *testing.T, state string) {
			must(t, os.WriteFile(filepath.Join(state, name), make([]byte, operation.RecordBytes+1), 0o600))
		}, repo.ErrOperationCorrupt},
		"readable by others": {func(t *testing.T, state string) {
			must(t, os.Chmod(filepath.Join(state, name), 0o640))
		}, repo.ErrOperationUnsafe},
		"a symlink": {func(t *testing.T, state string) {
			must(t, os.Remove(filepath.Join(state, name)))
			must(t, os.Symlink("deep-test-"+attempt(2).Attempt+".json", filepath.Join(state, name)))
		}, repo.ErrOperationUnsafe},
		"a state directory others can read": {func(t *testing.T, state string) {
			must(t, os.Chmod(state, 0o750))
		}, repo.ErrOperationUnsafe},
	} {
		r, state := kept(t, 2)
		c.spoil(t, state)
		history, err := r.History(background)
		if history.Records != nil || !errors.Is(err, c.want) {
			t.Error(label, err)
		}
	}
}

func TestAnAttemptThatChangesWhileItIsReadRefusesTheHistory(t *testing.T) {
	r, state := kept(t, 1)
	file := path(state, attempt(1))
	stats := 0
	fault(r, "stat", func() error {
		if stats++; stats == 2 {
			must(t, os.Chmod(file, 0o400))
		}
		return nil
	})
	if _, err := r.History(background); !errors.Is(err, errChanged) || !errors.Is(err, repo.ErrOperationUnreadable) {
		t.Fatal(err)
	}
}

func TestHistoryIsBounded(t *testing.T) {
	names := make([]string, operation.HistoryRecords+1)
	for i := range names {
		names[i] = "deep-test-" + attempt(i).Attempt + ".json"
	}
	if attempts, err := attemptsOf(names[1:]); err != nil || len(attempts) != operation.HistoryRecords {
		t.Fatal(err)
	}
	if _, err := attemptsOf(names); !errors.Is(err, errBound) || !errors.Is(err, repo.ErrOperationCorrupt) {
		t.Fatal(err)
	}
}

// Files at the bound of one record fill the bound of the history.
func TestHistoryBytesAreBounded(t *testing.T) {
	r, state := ledger(t)
	must(t, os.MkdirAll(state, 0o700))
	write := func(n int) {
		record := in(operation.Prepared)
		record.ID = attempt(n).Attempt
		data := spelled(t, record)
		padded := append(make([]byte, 0, operation.RecordBytes), data...)
		for len(padded) < operation.RecordBytes {
			padded = append(padded, ' ')
		}
		must(t, os.WriteFile(path(state, attempt(n)), padded, 0o600))
	}
	full := operation.HistoryBytes / operation.RecordBytes
	for i := range full {
		write(i)
	}
	if history, err := r.History(background); err != nil || history.Bytes != operation.HistoryBytes {
		t.Fatal(history.Bytes, err)
	}
	write(full)
	if _, err := r.History(background); !errors.Is(err, errBound) {
		t.Fatal(err)
	}
}
