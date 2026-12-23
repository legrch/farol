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

	domain "github.com/legrch/farol/modules/computer/domain/fence"
	files "github.com/legrch/farol/modules/computer/infra/repos/fence"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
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
