//go:build darwin || linux

package lifecycle

import (
	"io"
	"os"
	"runtime"
	"testing"
	"time"

	fence "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

// TestMain also runs the test binary as a Computer MCP process: it joins the
// prepared contract and lives until it is killed. It keeps no reference to its
// membership and collects garbage, as a caller that dropped it would.
func TestMain(m *testing.M) {
	root := os.Getenv("LIFETIME_MEMBER_ROOT")
	if root == "" {
		os.Exit(m.Run())
	}
	if code := serve(root, os.Getenv("LIFETIME_MEMBER_LEAVE") != ""); code != 0 {
		os.Exit(code)
	}
	collect()
	_, _ = os.Stdout.WriteString("joined\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// serve joins, and may fail to leave. It returns nothing that holds the member.
func serve(root string, leave bool) int {
	history, err := files.New(root)
	if err != nil {
		return 2
	}
	repo, err := markers.New(root)
	if err != nil {
		return 2
	}
	faulty := &faults{Repo: repo}
	s, err := New(faulty, fence.Borrow(fence.New(history, time.Now)))
	if err != nil {
		return 3
	}
	joined, err := s.Join(ctx, JoinCommand{Digest: a})
	if err != nil {
		return 4
	}
	if leave {
		faulty.unmark = errDisk
		if _, err := s.Leave(ctx, LeaveCommand{Member: joined.Member}); err == nil {
			return 5
		}
	}
	return 0
}

// collect runs the collector and lets what it queued run.
func collect() {
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
}
