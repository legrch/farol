//go:build darwin || linux

package engine

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The built engine approves no Codex route over settings that select no model,
// says which check refused, and forgets a route where there is none. An approval against a Codex
// is proven over the real owners in tests/integration/authority.
func TestTheEngineServesTheCodexRoute(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	project := "00000000-0000-4000-8000-000000000002"
	asked := wire.TaskCodexRouteApprove{WorkspaceId: fx.folder, ProjectId: &project, Sandbox: "read-only"}
	answer := func(method string, body any, operation string) wire.TaskCodexRouteAnswer {
		return data[wire.TaskCodexRouteAnswer](t, "TaskCodexRouteAnswer", e.ok(method, body, operation))
	}
	if got := answer("task.codex.route.approve", asked, "route"); got.Status != "refused" || value(got.Code) != "CODEX_TASK_ROUTE_REFUSED" || value(got.Detail) != "model_policy" || got.ExpiresAtMillis != nil {
		t.Fatalf("an approval over new settings: %s %s %s", got.Status, value(got.Code), value(got.Detail))
	}
	if got := answer("task.codex.route.revoke", wire.Empty{}, "forget"); got.Status != "done" {
		t.Fatalf("forgetting no route: %s %s", got.Status, value(got.Code))
	}
	if got := e.call("task.codex.route.revoke", wire.Empty{}, "forget"); got.Status != "unknown" {
		t.Fatalf("the repeat: %s %s", got.Status, value(got.Code))
	}
	e.stop(t)
}
