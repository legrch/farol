//go:build darwin || linux

package fence

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/fake"
)

// A refused admission that could not be given up is told as that, and keeps why
// it was refused.
func TestARefusedAdmissionThatStaysHeldIsUnknown(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := s.Raise(ctx, fence.Operation{
		ID:   "summary",
		Task: "task",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(ctx, nil); !errors.Is(err, domain.ErrFenceActive) || errors.Is(err, domain.ErrFenceRelease) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	repo.admission = errDisk
	if _, err := s.Admit(ctx, nil); !errors.Is(err, domain.ErrFenceRelease) || !errors.Is(err, domain.ErrFenceActive) || !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

// A raise is refused while the borrowed admission lasts, and one that only reads
// is told why it has to end.
func TestTheBorrowedAdmissionIsTheAcquisition(t *testing.T) {
	s, _, _ := fixture(t)
	summary := fence.Operation{
		ID:   "summary",
		Task: "task",
	}
	lock, err := s.Admit(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Raise(ctx, summary); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal("raised under an admission", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	told := make(chan error, 1)
	reading, err := s.Admit(ctx, func(why error) { told <- why })
	if err != nil {
		t.Fatal(err)
	}
	raised := make(chan error, 1)
	go func() {
		err := s.Raise(ctx, summary)
		raised <- err
	}()
	if why := <-told; !errors.Is(why, domain.ErrFenceActive) {
		t.Fatal(why)
	}
	if err := errors.Join(reading.Release(), <-raised); err != nil {
		t.Fatal(err)
	}
	if lock, err := s.Admit(ctx, nil); lock != nil || !errors.Is(err, domain.ErrFenceActive) {
		t.Fatal(lock, err)
	}
}

func TestBorrowedReadersExcludeARaiseUntilBothLeave(t *testing.T) {
	s, files, _ := fixture(t)
	other := New(files, s.now)
	called := 0
	end := func(error) { called++ }
	first, err := s.Admit(ctx, end)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Admit(ctx, end)
	if err != nil {
		t.Fatal(err)
	}
	if err := raise(other, "one", "task"); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal("raised past two readers", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if err := raise(other, "one", "task"); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal("first release gave up both locks", err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	err = raise(s, "summary", "task")
	if err != nil || called != 0 {
		t.Fatal("a released reader stayed registered", err, called)
	}
	if lock, err := s.Admit(ctx, end); lock != nil || !errors.Is(err, domain.ErrFenceActive) {
		t.Fatal("read beside an exclusive holder", lock, err)
	}
	if called != 0 {
		t.Fatal("a refused reader stayed registered", err, called)
	}
}

// Serve releases the borrowed admission before judging a Stop and on panic.
func TestBorrowedReaderLeavesOnEveryExit(t *testing.T) {
	s, files, root := fixture(t)
	store, err := lifecyclerepo.New(root)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := lifecyclecap.New(store, s)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := owner.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if err := owner.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: digest,
		Seen:   seen,
	}); err != nil {
		t.Fatal(err)
	}
	member := lifecyclesvc.New(lifecyclesvc.Deps{
		Gate:   &sync.Mutex{},
		Root:   owner,
		Fence:  s,
		Timers: &fake.Timers{},
	})
	t.Cleanup(func() { _ = member.End(ctx, lifecyclesvc.EndCommand{}) })
	if err := member.Admit(ctx, lifecyclesvc.AdmitCommand{Digest: digest}); err != nil {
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
			run := func(context.Context, lifecyclesvc.Under) {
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
				err := lifecyclesvc.For(member, run).Serve(call, lifecyclesvc.ServeCommand{Class: lifecyclesvc.Searching})
				if path == "release-error" && !errors.Is(err, domain.ErrFenceRelease) {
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
			if err := raise(s, "summary", "task"); err != nil {
				t.Fatal("reader kept its lock", err)
			}
			if err := s.Lower(ctx, "summary"); err != nil {
				t.Fatal("cannot release the test operation", err)
			}
		})
	}
}

func TestAnotherProcessesShellMarkerFencesEvenAfterItDied(t *testing.T) {
	s, _, root := fixture(t)
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "FENCE_SHELL_ROOT="+root)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = input.Close()
	})
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatal(line, err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrFenceUnread) {
		t.Fatal(err)
	}
	if _, err := s.Preserve(ctx); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal("archived beside a living owner", err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if err := admitted(t, s); !errors.Is(err, domain.ErrFenceUnread) {
		t.Fatal("a death proved the command over", err)
	}
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrFenceShell) {
		t.Fatal(err)
	}
	interrupted, err := s.Preserve(ctx)
	if err != nil || !interrupted {
		t.Fatal(interrupted, err)
	}
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
}
