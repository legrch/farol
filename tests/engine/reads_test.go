//go:build darwin || linux

// The reads of one connector session run beside each other.
package engine

import (
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// leaseAnswer is how long the adapter's stream waits for a call that is
// answered under its execution lease (apps/desktop/bridge/lane.ts). A call it
// gives up ends the stream, and with it every tool of the session.
const leaseAnswer = 18 * time.Second

// Four searches that each run to the five seconds a search may take are twenty
// seconds one after another, and a read sent behind them would wait for all of
// them.
func TestSlowSearchesOfOneSessionDoNotHoldBackItsOtherCalls(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	// Lines a search does not get through in its time: at each of a line's
	// thousand characters the pattern may begin and run a thousand further.
	fx.write(t, "workspace/slow.txt", strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000))
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()

	began := time.Now()
	var searches []string
	for range 4 {
		searches = append(searches, c.start("computer.workspace.search",
			c.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": "a.{0,1000}z"}), ""))
	}
	read := c.start("computer.workspace.read", c.target(map[string]any{"workspaceId": fx.folder, "relativePath": "status.txt"}), "")
	if got := data[wire.ComputerReadResponse](t, "ComputerReadResponse", c.outcome(read)); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("a read behind four searches was answered after %s", took)
	}
	for _, id := range searches {
		if got := c.outcome(id); value(got.Code) != "WORKSPACE_SEARCH_TIMEOUT" {
			t.Fatalf("a search: %s %s", got.Status, value(got.Code))
		}
	}
	if took := time.Since(began); took > leaseAnswer {
		t.Errorf("the last of four searches was answered after %s, past the %s the adapter waits", took, leaseAnswer)
	}
}
