//go:build darwin || linux

package authority_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	adapter "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The owner clears the route while an approval is under way, by the desktop's
// clear of the settings or by the route's own end. There was none to forget and he
// is told it is done, so that approval may save nothing after it.
func TestAClearEndsAnApprovalUnderWay(t *testing.T) {
	clears := map[string]func(*approving){
		"the desktop's": func(a *approving) {
			body, err := json.Marshal(wire.ComputerAuthorityChange{Command: `{"kind":"host.clear-codex-tasks"}`,
				Change: &wire.SettingsDocumentChange{Kind: "clearCodexRoute", Now: "2026-12-27T10:00:00.000Z", Input: `{}`}})
			if err != nil {
				t.Error(err)
				return
			}
			answer, err := a.desktop().Methods()["computer.authority.change"].Handle(context.Background(), envelope.Request{OperationID: "clear", Body: body})
			var cleared wire.ComputerAuthorityChanged
			if err != nil || json.Unmarshal(answer.Data, &cleared) != nil || cleared.Status != "done" {
				t.Error("the clear: ", answer, err)
			}
		},
		"the route's": func(a *approving) {
			if got, err := a.routes.Revoke(context.Background(), route.RevokeCommand{}); err != nil || got.Outcome != (route.Outcome{Status: route.Done}) {
				t.Error("the revocation: ", got, err)
			}
		},
	}
	for name, clear := range clears {
		for _, when := range []string{"once the settings were read", "while Codex is asked"} {
			t.Run(name+", "+when, func(t *testing.T) {
				a := approves(t)
				if a.listing = func() { clear(a) }; when == "once the settings were read" {
					a.read, a.listing = a.listing, nil
				}
				if got := a.approve(); got.Outcome != (route.Outcome{Status: route.Refused, Code: domain.InputInvalid}) {
					t.Errorf("%+v", got)
				}
				if saved := a.records.Current(context.Background()).At("nativeHosts.taskRoute"); saved != nil {
					t.Error("saved ", string(document.Compact(saved)))
				}
			})
		}
	}
}

// reading runs what a test does between the first look at the settings and
// everything after it.
type reading struct {
	peer.RouteSettings
	a *approving
}

func (r reading) Facts(ctx context.Context) (peer.RouteFacts, error) {
	facts, err := r.RouteSettings.Facts(ctx)
	if r.a.read != nil {
		r.a.read()
	}
	return facts, err
}

// desktop is the wire's route of a change of the authority over these owners.
func (a *approving) desktop() adapter.Calls {
	return adapter.Calls{Authority: a.changes, Settings: owner.Changes{Settings: a.saved},
		Desktop: idle{a.racing}, Commanded: func(context.Context, bool) {},
		State: bind.SettingsDocument(settingsrpc.New(a.saved).Shown), Claim: settingsrpc.Claims()}
}

// idle is a desktop with nothing under way.
type idle struct{ *racing }

func (idle) Facts() capability.ResumeFacts  { return capability.ResumeFacts{} }
func (idle) Quiet() (func(), bool)          { return func() {}, true }
func (idle) QuietForUpdate() (func(), bool) { return func() {}, true }
func (idle) Changed()                       {}
