//go:build darwin || linux

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestTheBorrowedHistoryIsTheArchive(t *testing.T) {
	s, _, root := fixture(t)
	if interrupted, err := Borrow(s).Preserve(ctx); interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	directory := filepath.Join(root, domain.Directory)
	if err := errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, domain.Shell("c")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := Borrow(s).Preserve(ctx); !interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	if err := os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := Borrow(s).Preserve(ctx); interrupted || !errors.Is(err, domain.ErrShell) {
		t.Fatal(interrupted, err)
	}
}

// A raise is refused while the borrowed admission lasts, and one that only reads
// is told why it has to end.
func TestTheBorrowedAdmissionIsTheAcquisition(t *testing.T) {
	s, _, _ := fixture(t)
	summary := RaiseCommand{Operation: domain.Operation{ID: "summary", Task: "task"}}
	lock, err := Borrow(s).Admit(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Raise(ctx, summary); !errors.Is(err, domain.ErrBusy) {
		t.Fatal("raised under an admission", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	told := make(chan error, 1)
	reading, err := Borrow(s).Admit(ctx, func(why error) { told <- why })
	if err != nil {
		t.Fatal(err)
	}
	raised := make(chan error, 1)
	go func() {
		_, err := s.Raise(ctx, summary)
		raised <- err
	}()
	if why := <-told; !errors.Is(why, domain.ErrActive) {
		t.Fatal(why)
	}
	if err := errors.Join(reading.Release(), <-raised); err != nil {
		t.Fatal(err)
	}
	if lock, err := Borrow(s).Admit(ctx, nil); lock != nil || !errors.Is(err, domain.ErrActive) {
		t.Fatal(lock, err)
	}
}
