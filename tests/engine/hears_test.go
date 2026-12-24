//go:build darwin || linux

package engine

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// hearingBound is how soon an MCP process hears that its connector stops. The
// Stop waits five seconds for it to leave.
const hearingBound = time.Second

// The owner stops the connector, or takes its folder away, while the MCP process
// has work under way. The process sent its watch after that work, as it does
// whenever an earlier watch was answered. It hears of the Stop at once, every
// call is still answered, and the process leaves in time: the Stop is confirmed.
func TestAMemberHearsAStopWhateverItHasUnderWay(t *testing.T) {
	t.Parallel()
	search := func(c *connector) string { return c.search("slow.txt", "a.{0,1000}z") }
	for name, work := range map[string]func(*connector) []string{
		"a large edit": func(c *connector) []string {
			return []string{c.start("computer.workspace.edit", c.edit("large.txt", digest(largeText), "end", "END"), "edit")}
		},
		"an edit behind a slow search": func(c *connector) []string {
			return []string{search(c), c.start("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), "edit")}
		},
		"more slow searches than have a place": func(c *connector) (calls []string) {
			for range 9 {
				calls = append(calls, search(c))
			}
			return calls
		},
		"a command": func(c *connector) []string {
			return []string{c.start("computer.process.start", wire.ComputerConnectorProcessStart{Execution: c.opened.Execution, CallId: c.callID(),
				WorkspaceId: c.folder, RelativeCwd: ".", Command: "sleep 60", Write: true}, "command")}
		},
	} {
		for _, taken := range []bool{false, true} {
			way := "the owner's Stop"
			if taken {
				way = "the folder taken away"
			}
			t.Run(name+", "+way, func(t *testing.T) {
				t.Parallel()
				if name == "a command" && (runtime.GOOS != "linux" || os.Geteuid() == 0) {
					t.Skip("NOT RUN: only the Linux fence, not run as root, gives a hermetic build a Shell")
				}
				fx := newFixture(t)
				fx.write(t, "workspace/status.txt", before)
				fx.write(t, "workspace/large.txt", largeText)
				fx.write(t, "workspace/slow.txt", strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000))
				e := fx.start(t)
				e.approve(fx.workspace, "write")
				if name == "a command" {
					allowCommands(e)
				}
				c := e.connect()
				c.discover()
				address := fx.runs(t)[0]

				calls := work(c)
				watch := c.start("computer.member.observe", wire.Empty{}, "")
				began := time.Now()
				var ended string
				if taken {
					ended = e.start("computer.authority.change", fx.takeAway(), "take-away")
				} else {
					ended = e.start("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop")
				}
				if heard := data[wire.ComputerMemberState](t, "ComputerMemberState", c.outcome(watch)); !heard.Stopping {
					t.Fatal("the watch ended without the Stop")
				}
				if took := time.Since(began); took > hearingBound {
					t.Errorf("the process heard of the Stop after %s", took)
				}
				for _, id := range calls {
					got := c.outcome(id)
					t.Logf("answered %s after %s: %s %s", id[len(id)-2:], time.Since(began), got.Status, value(got.Code))
				}
				// The Stop closes the wire once the process has left, which can
				// be before that is answered.
				c.start("computer.member.leave", wire.ComputerMemberLeave{EffectsUnresolved: true}, "")
				status, code := "", ""
				if taken {
					made := e.changed(e.outcome(ended))
					status, code = made.Status, value(made.Code)
				} else {
					stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped", e.outcome(ended))
					status, code = stopped.Status, value(stopped.Code)
				}
				t.Logf("ended after %s", time.Since(began))
				if status != "done" {
					t.Errorf("%s: %s %s", way, status, code)
				}
				gone(t, address)
				e.end(t)
			})
		}
	}
}

// The process asks for its watch again behind whatever it has sent. Here that is
// a slow search and an edit that waits for it to end: the watch is under way
// meanwhile, and its five seconds do not begin after them.
func TestAMembersWatchDoesNotWaitForWhatWasSentBeforeIt(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	file := fx.write(t, "workspace/status.txt", before)
	fx.write(t, "workspace/slow.txt", strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000))
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()

	search := c.search("slow.txt", "a.{0,1000}z")
	edit := c.start("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation)
	watch := c.start("computer.member.observe", wire.Empty{}, "")
	began := time.Now()
	if heard := data[wire.ComputerMemberState](t, "ComputerMemberState", c.outcome(watch)); heard.Stopping {
		t.Fatal("the watch tells a Stop that nobody asked")
	}
	if took := time.Since(began); took > 8*time.Second {
		t.Errorf("the watch was answered after %s", took)
	}
	expired(t, c.outcome(search))
	completed(t, c.outcome(edit), "status.txt")
	content(t, file, after)
	e.close(c, "stop")
	e.end(t)
}

// search starts one search of the first folder.
func (c *connector) search(relative, pattern string) string {
	c.t.Helper()
	return c.start("computer.workspace.search", c.target(map[string]any{"workspaceId": c.folder, "relativePath": relative, "pattern": pattern}), "")
}

// largeText is the largest file an edit takes, less a little.
var largeText = strings.Repeat("a line of a large file\n", 300_000) + "end\n"
