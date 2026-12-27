//go:build darwin || linux

package authority_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	adapter "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The owner clears the route while an approval is under way. There was none to
// forget and he is told it is done, so that approval may save nothing after it.
func TestAClearEndsAnApprovalUnderWay(t *testing.T) {
	a := approves(t)
	desktop := a.desktop()
	a.listing = func() {
		body, err := json.Marshal(wire.ComputerAuthorityChange{Command: `{"kind":"host.clear-codex-tasks"}`,
			Change: &wire.SettingsDocumentChange{Kind: "clearCodexRoute", Now: "2026-12-27T10:00:00.000Z", Input: `{}`}})
		if err != nil {
			t.Error(err)
			return
		}
		answer, err := desktop.Methods()["computer.authority.change"].Handle(context.Background(), envelope.Request{OperationID: "clear", Body: body})
		var cleared wire.ComputerAuthorityChanged
		if err != nil || json.Unmarshal(answer.Data, &cleared) != nil || cleared.Status != "done" {
			t.Error("the clear: ", answer, err)
		}
	}
	if got := a.approve(); got.Outcome != (route.Outcome{Status: route.Refused, Code: domain.InputInvalid}) {
		t.Errorf("%+v", got)
	}
	if saved := a.records.Current(context.Background()).At("nativeHosts.taskRoute"); saved != nil {
		t.Error("saved ", string(document.Compact(saved)))
	}
}

// The same through the route's own end, over the saved settings.
func TestARevocationEndsAnApprovalUnderWay(t *testing.T) {
	a := approves(t)
	a.listing = func() {
		if got, err := a.routes.Revoke(context.Background(), route.RevokeCommand{}); err != nil || got.Outcome != (route.Outcome{Status: route.Done}) {
			t.Error("the revocation: ", got, err)
		}
	}
	if got := a.approve(); got.Outcome != (route.Outcome{Status: route.Refused, Code: domain.InputInvalid}) {
		t.Errorf("%+v", got)
	}
	if saved := a.records.Current(context.Background()).At("nativeHosts.taskRoute"); saved != nil {
		t.Error("saved ", string(document.Compact(saved)))
	}
}

// desktop is the wire's route of a change of the authority over these owners.
func (a *approving) desktop() adapter.Calls {
	shown := policy.Document{Owner: a.saved}
	return adapter.Calls{Authority: a.changes, Settings: shown.Applied, Announced: shown.Announced, Unchanged: shown.Unchanged,
		Desktop: idle{a.racing}, Commanded: func(context.Context, bool) {}, State: shown.Shown, Claim: policy.Lifetime()}
}

// idle is a desktop with nothing under way.
type idle struct{ *racing }

func (idle) Facts() capability.ResumeFacts  { return capability.ResumeFacts{} }
func (idle) Quiet() (func(), bool)          { return func() {}, true }
func (idle) QuietForUpdate() (func(), bool) { return func() {}, true }
func (idle) Changed()                       {}
