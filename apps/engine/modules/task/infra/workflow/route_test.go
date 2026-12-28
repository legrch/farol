//go:build darwin || linux

package workflow

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

func TestControlsAskOnlyAPublishedFacade(t *testing.T) {
	f := runtimeNewFixture(t, 1, "task")
	facade := f.routes.selected["task"]
	var absent *control.Contract
	if !(Controls{}).Facade(facade) {
		t.Fatal("published facade refused")
	}
	b := f.authority.binding
	in := capability.WorkflowSelection{Provider: string(b.Provider), ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
	for _, retained := range []any{nil, absent, "facade"} {
		if (Controls{}).Facade(retained) {
			t.Fatal("accepted", retained)
		}
		if binding, answer, err := (Controls{}).Resolve(runtimeCtx, retained, in); binding != nil || answer != nil || err != wf.ErrWorkflowIdentity {
			t.Fatal(binding, answer, err)
		}
	}
	binding, answer, err := (Controls{}).Resolve(runtimeCtx, facade, in)
	if err != nil || binding == nil || *binding != b || answer.(*control.ResolveResponse) == nil {
		t.Fatal(binding, answer, err)
	}
	in.Effort = "another"
	if binding, answer, err = (Controls{}).Resolve(runtimeCtx, facade, in); binding != nil || answer != nil || err == nil {
		t.Fatal("refused selection answered", binding, answer, err)
	}
}

// A field lost here would let two different bindings compare equal.
func TestAnsweredBindingKeepsEveryField(t *testing.T) {
	root := func(p string) control.Root {
		return control.Root{Path: p + "/path", Device: p + "/device", Inode: p + "/inode", GitCommonDirectory: p + "/git"}
	}
	taskRoot := func(p string) task.Root {
		return task.Root{Path: p + "/path", Device: p + "/device", Inode: p + "/inode", GitCommonDirectory: p + "/git"}
	}
	got := answered(control.Binding{Provider: "codex", ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: root("p"), Writer: root("w"), ModelAlias: "alias", Model: "model", Effort: "effort", ConfigDigest: "digest"})
	want := task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: taskRoot("p"), Writer: taskRoot("w"), ModelAlias: "alias", Model: "model", Effort: "effort", ConfigDigest: "digest"}
	if got != want {
		t.Fatal(got)
	}
}

type opaqueRoutes struct {
	answer any
	err    error
}

func (r opaqueRoutes) Selected(context.Context, string) (any, error)         { return r.answer, r.err }
func (r opaqueRoutes) Original(context.Context, string, string) (any, error) { return r.answer, r.err }
func (r opaqueRoutes) Resolve(context.Context, capability.WorkflowSelection) (any, error) {
	return r.answer, r.err
}

func TestRoutedCarriesTheCapturedAnswerOrItsRefusal(t *testing.T) {
	broken := errors.New("refused")
	for _, c := range []struct {
		from opaqueRoutes
		want error
	}{{opaqueRoutes{err: broken}, broken}, {opaqueRoutes{answer: "other"}, wf.ErrWorkflowIdentity}} {
		r := routed{c.from}
		if got, err := r.Selected(runtimeCtx, "task"); got != nil || err != c.want {
			t.Fatal(got, err)
		}
		if got, err := r.Original(runtimeCtx, "task", "op"); got != nil || err != c.want {
			t.Fatal(got, err)
		}
		if got, err := r.Resolve(runtimeCtx, capability.WorkflowSelection{}); got != nil || err != c.want {
			t.Fatal(got, err)
		}
	}
	facade, resolved := &control.Contract{}, &control.ResolveResponse{}
	if got, err := (routed{opaqueRoutes{answer: facade}}).Selected(runtimeCtx, "task"); got != facade || err != nil {
		t.Fatal(got, err)
	}
	if got, err := (routed{opaqueRoutes{answer: facade}}).Original(runtimeCtx, "task", "op"); got != facade || err != nil {
		t.Fatal(got, err)
	}
	if got, err := (routed{opaqueRoutes{answer: resolved}}).Resolve(runtimeCtx, capability.WorkflowSelection{}); got != resolved || err != nil {
		t.Fatal(got, err)
	}
}
