//go:build darwin || linux

package fence

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
)

// TestMain also runs the test binary as another owner's process: it admits one
// effect, reserves a shell command and lives until it is killed.
func TestMain(m *testing.M) {
	root := os.Getenv("FENCE_SHELL_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	repo, err := files.New(root)
	if err != nil {
		os.Exit(2)
	}
	owner := New(repo, time.Now)
	if role := os.Getenv("FENCE_HOLDER_ROLE"); role != "" {
		os.Exit(hold(owner, repo, role))
	}
	held, err := owner.Acquire(ctx, AcquireCommand{})
	if err != nil {
		os.Exit(3)
	}
	if _, err := owner.Reserve(ctx, ReserveCommand{OperationID: "cmd"}); err != nil {
		os.Exit(4)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = held.Lock.Release()
	os.Exit(0)
}

// hold takes what a drain or a raise under way holds, and lives until killed.
func hold(owner *Service, repo *files.Repo, role string) int {
	if role == "drain" {
		if _, err := owner.Drain(ctx, DrainCommand{}); err != nil {
			return 3
		}
	} else {
		if _, err := repo.Mutation(ctx, 0); err != nil {
			return 3
		}
		if _, busy, err := repo.Admission(ctx, true); err != nil || busy {
			return 4
		}
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// A core that dies holding a drain or a raise leaves its mutation directory:
// effects run again, nothing is raised or drained until a fresh start.
func TestWhatTheNextStartFindsAfterAHolderDied(t *testing.T) {
	for _, role := range []string{"drain", "raise"} {
		t.Run(role, func(t *testing.T) {
			s, _, root := fixture(t)
			s.patience = 0
			child := exec.Command(os.Args[0], "-test.run=^$")
			child.Env = append(os.Environ(), "FENCE_SHELL_ROOT="+root, "FENCE_HOLDER_ROLE="+role)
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
			if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
				t.Fatal("an effect ran beside the holder", err)
			}
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = child.Wait()
			if err := admitted(t, s); err != nil {
				t.Fatal(err)
			}
			if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrHeld) {
				t.Fatal(err)
			}
			if _, err := s.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrHeld) {
				t.Fatal(err)
			}
			if _, err := s.Archive(ctx, ArchiveCommand{}); err != nil {
				t.Fatal(err)
			}
			if err := raise(s, "1", "t"); err != nil {
				t.Fatal(err)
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
	if err := admitted(t, s); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
	if _, err := s.Archive(ctx, ArchiveCommand{}); !errors.Is(err, domain.ErrBusy) {
		t.Fatal("archived beside a living owner", err)
	}
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); !errors.Is(err, domain.ErrOwner) {
		t.Fatal(err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if err := admitted(t, s); !errors.Is(err, domain.ErrUnread) {
		t.Fatal("a death proved the command over", err)
	}
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrShell) {
		t.Fatal(err)
	}
	result, err := s.Archive(ctx, ArchiveCommand{})
	if err != nil || !result.Interrupted {
		t.Fatal(result, err)
	}
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheOwnerClearsItsMarkerAndQuarantineFencesTheOwnerToo(t *testing.T) {
	s, repo, root := fixture(t)
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
	reserve := func() {
		if _, err := s.Reserve(ctx, ReserveCommand{OperationID: "cmd"}); err != nil {
			t.Fatal(err)
		}
	}
	reserve()
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
	other := New(repo, time.Now)
	if err := admitted(t, other); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
	repo.sync = errDisk
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	// Still owned, and already gone: there is nothing to prove over.
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); !errors.Is(err, domain.ErrOwner) {
		t.Fatal(err)
	}
	repo.sync = nil
	reserve()
	if _, err := s.Quarantine(ctx, QuarantineCommand{OperationID: "cmd"}); err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); !errors.Is(err, domain.ErrOwner) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, domain.Directory, domain.Shell("cmd"))); err != nil {
		t.Fatal(err)
	}
}

// The TypeScript fence stayed shut for good once a holder of the mutation
// directory died. Here a fresh start, which holds the lifetime and the
// admission alone, takes an empty one back.
func TestAFreshStartReclaimsAnEmptyMutationDirectory(t *testing.T) {
	s, _, root := fixture(t)
	s.patience = 0
	left := filepath.Join(root, domain.Mutation)
	leave := func() {
		t.Helper()
		if err := os.Mkdir(left, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	archive := func() error {
		_, err := s.Archive(ctx, ArchiveCommand{})
		return err
	}
	// Beside an effect nothing is proven about who made it.
	effect, err := s.Acquire(ctx, AcquireCommand{})
	if err != nil {
		t.Fatal(err)
	}
	leave()
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
	if err := archive(); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err != nil {
		t.Fatal("a directory was taken beside an effect", err)
	}
	if err := effect.Lock.Release(); err != nil {
		t.Fatal(err)
	}

	if err := archive(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the directory stayed", err)
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}

	// One that is not empty is not a holder's: it stays and keeps refusing.
	leave()
	if err := os.WriteFile(filepath.Join(left, "kept"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := archive(); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "2", "t"); !errors.Is(err, domain.ErrHeld) {
		t.Fatal(err)
	}
}
