package delegation

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func TestMissingSeesATypedNil(t *testing.T) {
	var typedNil *delegationTestProvider
	var nilMap map[string]int
	var nilFunc func()
	for _, v := range []any{nil, typedNil, nilMap, nilFunc, []int(nil), (chan int)(nil)} {
		if !Missing(v) {
			t.Fatalf("missing value %#v admitted", v)
		}
	}
	if Missing(0) || Missing(&delegationTestProvider{}) {
		t.Fatal("present value refused")
	}
}

// runtimeTestObserved records that Task still reaches the observed dispatch
// through the budget wrapper.
type runtimeTestObserved struct {
	*delegationTestProvider
	observed int
}

func (p *runtimeTestObserved) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	p.observed++
	return p.delegationTestProvider.DispatchObserved(ctx, d, progress, event)
}

func runtimeTestComposition(t *testing.T) (*delegationTestFixture, Composition) {
	t.Helper()
	f := delegationTestSetup(t, task.Codex)
	route, err := f.owner.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn-1"})
	if err != nil {
		t.Fatal(err)
	}
	return f, Composition{Route: route, Binding: f.provider.binding, Authority: f.provider, Provider: f.provider, Fingerprint: intent.Fingerprint, Progress: progress.NewProgress}
}

func TestComposeRefusesInTheSelectedOrder(t *testing.T) {
	_, in := runtimeTestComposition(t)
	var typed *delegationTestProvider
	for _, c := range []struct {
		edit func(*Composition)
		code string
	}{
		{func(c *Composition) { c.Route, c.Binding, c.Authority = nil, task.Binding{}, nil }, "TASK_RUNTIME_OWNER_UNAVAILABLE"},
		{func(c *Composition) { c.Binding, c.Authority = task.Binding{}, nil }, "TASK_RUNTIME_INPUT_INVALID"},
		{func(c *Composition) { c.Authority, c.Provider = typed, nil }, "TASK_RUNTIME_AUTHORITY_UNAVAILABLE"},
		{func(c *Composition) { c.Provider = typed }, "TASK_RUNTIME_PROVIDER_UNAVAILABLE"},
		{func(c *Composition) { c.Fingerprint = nil }, "TASK_RUNTIME_UNAVAILABLE"},
	} {
		edited := in
		c.edit(&edited)
		r, err := Compose(edited)
		if r != nil {
			t.Fatal("refused composition built a runtime", c.code)
		}
		delegationTestComposed(t, err, c.code)
	}
}

func TestComposeBuildsOneOwnedServiceOnOneRoute(t *testing.T) {
	f, in := runtimeTestComposition(t)
	provider := &runtimeTestObserved{delegationTestProvider: f.provider}
	var delivery peer.Delivery
	in.Provider, in.Delivery = provider, delivery
	r, err := Compose(in)
	if err != nil || r.service == nil || r.Control() == nil || r.Observation() == nil || r.Admission() == nil {
		t.Fatal(r, err)
	}
	ctx := context.Background()
	if _, err = r.Control().Create(ctx, controlct.CreateRequest{OperationID: "create", TaskID: "task", Message: "first", Selection: controlct.Selection{Provider: "codex", ProjectID: "project", WorkspaceID: "workspace", ModelAlias: "alias", Effort: "high"}, Parent: controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"}}); err != nil {
		t.Fatal(err)
	}
	if provider.observed != 1 {
		t.Fatal("observed dispatch lost behind the budget", provider.observed)
	}
	// Observation reads the same owner, and admission names the same turn.
	page, err := r.Observation().Read(ctx, observationct.Request{TaskID: "task", DispatchID: "create", Limit: 1})
	if err != nil || page.DispatchID != "create" {
		t.Fatal(page, err)
	}
	var current *admissionct.Binding
	err = r.Admission().WithCurrent(ctx, func(b *admissionct.Binding) error { current = b; return nil })
	if err != nil || current == nil || current.TurnID != "turn-1" || current.TaskEpoch != 1 {
		t.Fatal("admission left the selected route", current, err)
	}
	reconnected, err := r.Reconnect()
	if err != nil || reconnected == nil || reconnected == r.Control() {
		t.Fatal(reconnected, err)
	}
	op, err := reconnected.Operation(ctx, controlct.OperationRequest{OperationID: "create"})
	if err != nil || op.TaskID != "task" || provider.observed != 1 {
		t.Fatal(op, err, provider.observed)
	}
	var absent *Runtime
	if got, err := absent.Reconnect(); got != nil || err == nil {
		t.Fatal(got, err)
	}
	if absent.Control() != nil || absent.Observation() != nil || absent.Admission() != nil {
		t.Fatal("absent runtime published a facade")
	}
}

func TestCheckSelectionAndHostRefuseBeforeConstruction(t *testing.T) {
	_, in := runtimeTestComposition(t)
	scope := admissionScope(in.Route.Selection())
	if err := checkSelection(in.Route, in.Binding, in.Binding, scope); err != nil {
		t.Fatal(err)
	}
	other := in.Binding
	other.Model = "other"
	delegationTestComposed(t, checkSelection(in.Route, in.Binding, other, scope), "TASK_RUNTIME_IDENTITY_MISMATCH")
	scope.TaskEpoch++
	delegationTestComposed(t, checkSelection(in.Route, in.Binding, in.Binding, scope), "TASK_RUNTIME_IDENTITY_MISMATCH")
}

// openTestClaude scripts one selected invocation and records what was asked.
type openTestClaude struct {
	binding            task.Binding
	scope              task.AdmissionBinding
	native, contract   any
	provider           client.Provider
	check, build, hold error
	asked              []string
}

func (c *openTestClaude) Selected() (task.Binding, task.AdmissionBinding) {
	return c.binding, c.scope
}
func (c *openTestClaude) Check() error     { c.asked = append(c.asked, "check"); return c.check }
func (c *openTestClaude) Held() (any, any) { return c.native, c.contract }
func (c *openTestClaude) Native(repo.SelectedJournal) (client.Provider, error) {
	c.asked = append(c.asked, "native")
	return c.provider, c.build
}
func (c *openTestClaude) Preselect() error { c.asked = append(c.asked, "preselect"); return c.hold }

func openTestInputs(t *testing.T) (Inputs, Composition) {
	t.Helper()
	f, in := runtimeTestComposition(t)
	return Inputs{Route: in.Route, Binding: in.Binding, Authority: in.Authority, Codex: &runtimeTestObserved{delegationTestProvider: f.provider}}, in
}

func TestOpenNeverSwitchesTheBoundProvider(t *testing.T) {
	in, composed := openTestInputs(t)
	r, err := Open(in, composed.Fingerprint, composed.Progress)
	if err != nil || r.Control() == nil {
		t.Fatal(r, err)
	}
	var typed *runtimeTestObserved
	for name, c := range map[string]struct {
		edit func(*Inputs)
		code string
	}{
		"checked first": {func(in *Inputs) { in.Route, in.Codex = nil, nil }, "TASK_RUNTIME_OWNER_UNAVAILABLE"},
		"no codex":      {func(in *Inputs) { in.Codex = typed }, "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE"},
		// The other executor is present and is still not chosen.
		"no claude": {func(in *Inputs) { in.Binding.Provider = task.Claude }, "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE"},
		"unknown":   {func(in *Inputs) { in.Binding.Provider = "other" }, "TASK_RUNTIME_INPUT_INVALID"},
	} {
		edited := in
		c.edit(&edited)
		r, err := Open(edited, composed.Fingerprint, composed.Progress)
		if r != nil {
			t.Fatal("refused selection built a runtime", name)
		}
		delegationTestComposed(t, err, c.code)
	}
}

func TestOpenAsksTheSelectedInvocationInOrder(t *testing.T) {
	in, composed := openTestInputs(t)
	in.Binding.Provider, in.Codex = task.Claude, nil
	scope := admissionScope(in.Route.Selection())
	unknown := profilesvc.Refuse("TASK_RUNTIME_OUTCOME_UNKNOWN")
	var typed *delegationTestProvider
	for name, c := range map[string]struct {
		claude openTestClaude
		asked  []string
		code   string
	}{
		"crossed":  {openTestClaude{scope: task.AdmissionBinding{}}, nil, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		"invalid":  {openTestClaude{scope: scope, check: task.ErrInvalid, native: 1}, []string{"check"}, "TASK_RUNTIME_INPUT_INVALID"},
		"no host":  {openTestClaude{scope: scope, native: typed, contract: typed}, []string{"check"}, "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE"},
		"refused":  {openTestClaude{scope: scope, contract: 1, hold: task.ErrUnknown}, []string{"check", "preselect"}, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		"deferred": {openTestClaude{scope: scope, contract: 1}, []string{"check", "preselect"}, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE"},
		"native":   {openTestClaude{scope: scope, native: 1, build: unknown}, []string{"check", "native"}, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
	} {
		invocation := c.claude
		invocation.binding = in.Binding
		edited := in
		edited.Claude = &invocation
		r, err := Open(edited, composed.Fingerprint, composed.Progress)
		if r != nil || !slices.Equal(invocation.asked, c.asked) {
			t.Fatal(name, r, invocation.asked)
		}
		delegationTestComposed(t, err, c.code)
		if name == "native" && err != unknown {
			t.Fatal("native refusal was classified again", err)
		}
	}
	provider := &delegationTestProvider{binding: in.Binding}
	in.Claude = &openTestClaude{binding: in.Binding, scope: scope, native: 1, provider: provider}
	if r, err := Open(in, composed.Fingerprint, composed.Progress); err != nil || r.Control() == nil {
		t.Fatal(r, err)
	}
}

// Open refuses a binding it cannot validate first, so the switch is asked
// directly: a provider it does not know takes no executor that happens to be
// present.
func TestSelectedProviderRefusesAnUnknownProvider(t *testing.T) {
	in, _ := openTestInputs(t)
	in.Binding.Provider, in.Claude = "other", &openTestClaude{}
	provider, err := selectedProvider(in)
	if provider != nil {
		t.Fatal("unknown provider took an executor", provider)
	}
	delegationTestComposed(t, err, "TASK_RUNTIME_INPUT_INVALID")
}
