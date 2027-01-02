//go:build linux

package engine

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// fills sets what a file of the running engine may still grow to, which is how
// its disk fills here: a write over it fails EFBIG.
func (e *engine) fills(t *testing.T, size uint64) {
	t.Helper()
	must(t, unix.Prlimit(e.command.Process.Pid, unix.RLIMIT_FSIZE, &unix.Rlimit{
		Cur: size,
		Max: unix.RLIM_INFINITY,
	}, nil))
}

// A Stop on a full disk leaves its marker cut short. It stands as a Stop: a
// later core takes the folder away and starts the connector again, in either
// order, and the start ends the marker.
func TestAStopCutShortByAFullDiskEnds(t *testing.T) {
	t.Parallel()
	for name, startsFirst := range map[string]bool{
		"start first":     true,
		"take away first": false,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx, e, client := serving(t)
			marker := filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle", "stopping")
			e.fills(t, 0)
			until := soon(answerBound)
			e.await(e.start("computer.connector.stop", wire.ComputerConnectorStop{
				Kind:           "owner",
				DeadlineMillis: &until,
			}, "stop-full"))
			// The Access Store is left unread after its failed write.
			e.kill(t)
			if raw, err := os.ReadFile(marker); err != nil || len(raw) != 0 {
				t.Fatalf("the marker was not cut short: %q %v", raw, err)
			}

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			starts := func() {
				if got := next.starts("start", "again"); got != "done" {
					t.Fatal("the owner's start after the Stop:", got)
				}
				if _, err := os.Lstat(marker); !os.IsNotExist(err) {
					t.Fatal("the start left the marker:", err)
				}
			}
			if startsFirst {
				starts()
				next.authority("take-away", fx.takeAway())
			} else {
				next.authority("take-away", fx.takeAway())
				next.approve(fx.workspace, "write")
				next.push(client, false)
				starts()
			}
			next.end(t)
		})
	}
}

// A full disk at a member's join publishes no marker of it: the next core starts
// the connector as ever.
func TestAJoinOnAFullDiskClosesNothing(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	c, member := e.attaches()
	e.fills(t, 0)
	if code := c.refused("computer.member.join", wire.ComputerMemberJoin{Digest: member}, ""); code == "" {
		t.Fatal("the join on a full disk gave no code")
	}
	directory := filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle")
	for _, pattern := range []string{"active-*", ".writing-*"} {
		if found, err := filepath.Glob(filepath.Join(directory, pattern)); err != nil || len(found) != 0 {
			t.Fatal("left of a join that failed:", found, err)
		}
	}
	e.kill(t)

	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	if got := next.starts("start", "again"); got != "done" {
		t.Fatal("the start after the join on a full disk:", got)
	}
	next.joins()
	next.end(t)
}
