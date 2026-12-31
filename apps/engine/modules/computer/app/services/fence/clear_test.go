//go:build darwin || linux

package fence

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestOnlyTheOwnerClearsItsMarker(t *testing.T) {
	s, repo, _ := fixture(t)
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
