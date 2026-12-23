//go:build darwin || linux

package engine

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An engine that ends with work under way, by the desktop's Quit or a kill: a routed turn
// whose Send was pressed and whose tool call is open, and a running tunnel. The
// tunnel's process does not outlive it, the next run does not know how the turn
// ended and never sends its request again. A killed edit is in the edit
// scenarios.
func TestWorkUnderWayEndsUnknownAndIsNeverRepeated(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *engine){
		"a graceful stop": func(t *testing.T, e *engine) { e.stop(t) },
		"a kill":          func(t *testing.T, e *engine) { e.kill(t) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.ok("task.registry.open", wire.Empty{}, "open-tasks")
			client := fx.standIn(t)
			e.push(client, 1, false)
			e.choose(client)
			e.connects("connect")
			listens := fx.runs(t)[0]
			got, _ := e.sentTurn()
			route[wire.ChatRouteCalled](e, "call", "ChatRouteCalled", wire.ChatRouteCall{Turn: got.Turn, Request: "tool-1", Digest: digest("call")}, "call")

			end(t, e)
			gone(t, listens)

			next := fx.start(t)
			next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
			if task := next.tasks()[thread]; task.Lifecycle != "outcome_unknown" || task.TurnInFlight {
				t.Fatalf("the task of the turn under way: %+v", task)
			}
			next.resent("admit-after")
			if seen := next.observe(wire.ComputerTunnelObserve{}); seen.State.Running {
				t.Fatalf("a tunnel runs in the next run: %+v", seen.State)
			}
		})
	}
}
