//go:build darwin || linux

package fence

import (
	"io"
	"os"
	"testing"
	"time"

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
