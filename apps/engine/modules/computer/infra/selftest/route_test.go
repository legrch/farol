package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// serviceFake answers a catalogue of its own; it refuses every other call of an
// ended caller, as the service without its dependencies does.
type serviceFake struct {
	*workspacesvc.Service
	catalogue *workspacesvc.CatalogueResult
	err       error
}

func (s serviceFake) Catalogue(context.Context, workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error) {
	return s.catalogue, s.err
}

// routeFake is one slot route over a workspace.
type routeFake struct {
	native store.Workspace
	calls  *[]string
	err    error
	served serviceFake
}

type namedWorkspace struct {
	store.Workspace
	name string
}

func (r *routeFake) Over(native store.Workspace) *routeFake {
	return &routeFake{native, r.calls, r.err, r.served}
}
func (r *routeFake) Contract(_ context.Context, b peer.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
	*r.calls = append(*r.calls, "contract "+r.native.(namedWorkspace).name+" "+b.TurnID+" "+string(kind))
	return workspacect.New(r.served), r.err
}
func (r *routeFake) Catalogue(_ context.Context, b peer.TaskBinding) (*workspacect.Contract, error) {
	*r.calls = append(*r.calls, "catalogue "+r.native.(namedWorkspace).name+" "+b.TurnID)
	return workspacect.New(r.served), r.err
}

func TestCallsSelectTheRouteOfTheMomentOverTheChecksWorkspace(t *testing.T) {
	calls, selections := []string{}, 0
	refuse := authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	call := Calls(func() *routeFake {
		selections++
		return &routeFake{namedWorkspace{name: "original"}, &calls, refuse, serviceFake{}}
	})
	if selections != 0 {
		t.Fatal("selected before it was asked", selections)
	}
	binding := peer.TaskBinding{TurnID: "turn"}
	for _, c := range []capability.SelfTestCall{
		{Workspace: namedWorkspace{name: "check"}, Binding: binding, Capability: authority.Read, Input: client.SelfTestCheckInput{Kind: client.SelfTestRead}},
		{Workspace: namedWorkspace{name: "scan"}, Binding: binding, Capability: authority.Read, Input: client.SelfTestCheckInput{Kind: client.SelfTestCatalogue}},
	} {
		// A raw authority refusal of the selection is classified, and gains no
		// contract's code.
		_, err := call(context.Background(), c)
		var f *mutation.SelfTestFailure
		if !errors.As(err, &f) || f.Mutation != nil || f.Workspace != nil {
			t.Fatal("selection refusal", c.Input.Kind, err)
		}
	}
	if selections != 2 || !slices.Equal(calls, []string{"contract check turn " + string(authority.Read), "catalogue scan turn"}) {
		t.Fatal(selections, calls)
	}
}

// Every check's refusal reaches the plan with the workspace contract's code.
func TestCallsClassifyTheContractsRefusal(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	calls := []string{}
	served := serviceFake{err: authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")}
	call := Calls(func() *routeFake { return &routeFake{calls: &calls, served: served} })
	for _, kind := range []client.SelfTestCheckKind{client.SelfTestRead, client.SelfTestList, client.SelfTestSearch, client.SelfTestBootstrap, client.SelfTestCatalogue} {
		out, err := call(ended, capability.SelfTestCall{Workspace: namedWorkspace{}, Input: client.SelfTestCheckInput{Kind: kind}})
		var f *mutation.SelfTestFailure
		if out != nil || !errors.As(err, &f) || f.Mutation != nil || f.Workspace == nil || f.Workspace.Code == "" || f.Workspace.Retry != "never" {
			t.Fatal(kind, out, err)
		}
	}
	if out, err := call(context.Background(), capability.SelfTestCall{Workspace: namedWorkspace{}, Input: client.SelfTestCheckInput{Kind: "other"}}); out != nil || !errors.Is(err, errUnknown) {
		t.Fatal("unknown kind", out, err)
	}
}

// A catalogue check keeps whether the very workspace is listed, and the code
// that refuses it.
func TestCallsMatchTheCheckedWorkspaceInTheCatalogue(t *testing.T) {
	calls := []string{}
	served := serviceFake{catalogue: &workspacesvc.CatalogueResult{Workspaces: []workspacesvc.CatalogueEntry{{WorkspaceID: "work"},
		{WorkspaceID: "refused", Refusal: workspacesvc.CatalogueRefusal{Code: "WORKSPACE_ROOT_CHANGED", Source: "native-workspace"}}}}}
	call := Calls(func() *routeFake { return &routeFake{calls: &calls, served: served} })
	for workspace, want := range map[string]client.SelfTestCheck{
		"work":    {Match: true, MatchCode: "MISMATCH"},
		"refused": {MatchCode: "WORKSPACE_ROOT_CHANGED"},
		"absent":  {MatchCode: "MISMATCH"},
	} {
		out, err := call(context.Background(), capability.SelfTestCall{Workspace: namedWorkspace{}, Input: client.SelfTestCheckInput{Kind: client.SelfTestCatalogue, WorkspaceID: workspace, Mismatch: "MISMATCH"}})
		if err != nil || out == nil || out.Match != want.Match || out.MatchCode != want.MatchCode {
			t.Fatal(workspace, out, err)
		}
	}
}
