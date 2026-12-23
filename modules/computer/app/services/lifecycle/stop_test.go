//go:build darwin || linux

package lifecycle

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fence "github.com/legrch/farol/modules/computer/app/services/fence"
	fences "github.com/legrch/farol/modules/computer/domain/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// TestMain also runs the test binary as a Computer MCP process: it joins the
// prepared contract and lives until it is killed.
func TestMain(m *testing.M) {
	root := os.Getenv("LIFETIME_MEMBER_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	history, err := files.New(root)
	if err != nil {
		os.Exit(2)
	}
	repo, err := markers.New(root)
	if err != nil {
		os.Exit(2)
	}
	s, err := New(repo, fence.Borrow(fence.New(history, time.Now)))
	if err != nil {
		os.Exit(3)
	}
	if _, err := s.Join(ctx, JoinCommand{Digest: a}); err != nil {
		os.Exit(4)
	}
	_, _ = os.Stdout.WriteString("joined\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestAStopIsProvenOnlyOnceTheOtherProcessIsGone(t *testing.T) {
	s, repo, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "LIFETIME_MEMBER_ROOT="+root)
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
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "joined\n" {
		t.Fatal(line, err)
	}
	stop(t, s)
	short := time.Millisecond
	if _, err := s.Wait(ctx, WaitCommand{Patience: short}); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	if _, err := s.Confirm(ctx, ConfirmCommand{Patience: short}); !errors.Is(err, domain.ErrMember) {
		t.Fatal("confirmed beside a living member", err)
	}
	if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal(proof, err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Confirm(ctx, ConfirmCommand{}); err != nil {
		t.Fatal(err)
	}
	proof, err := s.Proof(ctx, ProofQuery{})
	if err != nil || proof.Proof == nil || proof.Proof.Lifetime == "" || proof.Proof.Stop != 1 || proof.Proof.Preparation != 1 {
		t.Fatal(proof, err)
	}
	entries, err := repo.Entries()
	if err != nil || !strings.Contains(strings.Join(entries, " "), "active-") {
		t.Fatal("the dead member's history is gone", entries, err)
	}
	// Another owner reads the same markers and knows of no proof.
	other, _, _ := at(t, root)
	if got := observe(t, other); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestANewerStopDuringAProofLeavesItUnconfirmed(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.releasing = func(string) { stop(t, s) }
	if _, err := s.Confirm(ctx, ConfirmCommand{}); !errors.Is(err, domain.ErrStop) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestAProofThatCannotGiveTheLockUpConfirmsNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.release = errDisk
	if _, err := s.Confirm(ctx, ConfirmCommand{}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

// Once the new owner is admitted something has started: history that cannot be
// preserved then leaves the start unknown, never refused.
func TestAFreshStartWhoseHistoryFailsAfterTheAdmissionIsUnknown(t *testing.T) {
	s, _, root := fixture(t)
	directory := filepath.Join(root, "execution-fence")
	admit := func(context.Context) error {
		return errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600))
	}
	_, err := s.Fresh(ctx, FreshCommand{Admit: admit})
	if !errors.Is(err, fences.ErrShell) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestFreshHoldsTheLifetimeThroughTheAdmission(t *testing.T) {
	s, repo, root := fixture(t)
	stop(t, s)
	other, _, _ := at(t, root)
	admit := func(inner error) FreshCommand {
		return FreshCommand{Admit: func(ctx2 context.Context) error {
			if _, err := repo.Repo.Lock(ctx2, false, 0); !errors.Is(err, domain.ErrMember) {
				t.Fatal("a member could join during the admission", err)
			}
			return inner
		}}
	}
	if _, err := other.Fresh(ctx, admit(errDisk)); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	if got := observe(t, other); !got.Unconfirmed {
		t.Fatal("a failed start passed the stop", got)
	}
	result, err := other.Fresh(ctx, admit(nil))
	if err != nil || result.Interrupted {
		t.Fatal(result, err)
	}
	if got := observe(t, other); !got.Stopping || got.Unconfirmed {
		t.Fatal(got)
	}
	if proof, err := other.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal("a fresh start acknowledged a stop", proof, err)
	}
}
