//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/fake"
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

func TestBorrowedReadersExcludeADrainUntilBothLeave(t *testing.T) {
	s, files, _ := fixture(t)
	other := New(files, s.now)
	called := 0
	end := func(error) { called++ }
	first, err := Borrow(s).Admit(ctx, end)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Borrow(s).Admit(ctx, end)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrBusy) {
		t.Fatal("drained past two readers", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrBusy) {
		t.Fatal("first release gave up both locks", err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	drained, err := s.Drain(ctx, DrainCommand{})
	if err != nil || called != 0 {
		t.Fatal("a released reader stayed registered", err, called)
	}
	if lock, err := Borrow(s).Admit(ctx, end); lock != nil || !errors.Is(err, domain.ErrDraining) {
		t.Fatal("read beside an exclusive holder", lock, err)
	}
	if err := drained.Lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "summary", "task"); err != nil || called != 0 {
		t.Fatal("a refused reader stayed registered", err, called)
	}
}

// Serve releases the borrowed admission before judging a Stop and on panic.
func TestBorrowedReaderLeavesOnEveryExit(t *testing.T) {
	s, files, root := fixture(t)
	store, err := markers.New(root)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := lifecycle.New(store, Borrow(s))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := owner.Proof(ctx, lifecycle.ProofQuery{})
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if _, err := owner.Prepare(ctx, lifecycle.PrepareCommand{Digest: digest, Seen: proof.Revision}); err != nil {
		t.Fatal(err)
	}
	member := lifecycle.Connect(owner, lifecycle.ConnectionDependencies{Gate: &sync.Mutex{}, Fence: Borrow(s), Timers: &fake.Timers{}})
	t.Cleanup(member.End)
	if _, err := member.Admit(ctx, lifecycle.AdmitCommand{Digest: digest}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"return", "cancel", "panic", "release-error"} {
		t.Run(path, func(t *testing.T) {
			if path == "release-error" {
				files.admission = errDisk
			}
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			ran := false
			run := func(context.Context, lifecycle.Under) {
				ran = true
				switch path {
				case "cancel":
					cancel()
				case "panic":
					panic(errDisk)
				}
			}
			func() {
				if path == "panic" {
					defer func() {
						if recover() != errDisk {
							t.Fatal("call panic lost")
						}
					}()
				}
				_, err := member.Serve(call, lifecycle.ServeCommand{Class: lifecycle.Searching, Run: run})
				if path == "release-error" && !errors.Is(err, domain.ErrRelease) {
					t.Fatal("release failure lost", err)
				}
				if (path == "return" || path == "cancel") && err != nil {
					t.Fatal(err)
				}
			}()
			files.admission = nil
			if !ran || len(s.readers.under) != 0 {
				t.Fatal("reader registration", ran, len(s.readers.under))
			}
			drained, err := s.Drain(ctx, DrainCommand{})
			if err != nil {
				t.Fatal("reader kept its lock", err)
			}
			if err := drained.Lock.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
