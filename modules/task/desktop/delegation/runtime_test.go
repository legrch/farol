package delegation

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	admissionct "github.com/legrch/farol/modules/task/contracts/admission"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	observationct "github.com/legrch/farol/modules/task/contracts/observation"
	"github.com/legrch/farol/modules/task/domain/task"
	progress "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/intent"
)

func TestRuntimeFailureCodesStayExact(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{task.ErrInvalid, "TASK_RUNTIME_INPUT_INVALID"},
		{task.ErrIdentity, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		{task.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		{task.ErrUnsupported, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		{task.ErrState, "TASK_RUNTIME_UNAVAILABLE"},
		{errors.New("private"), "TASK_RUNTIME_UNAVAILABLE"},
		{errors.Join(errors.New("private"), task.ErrUnknown), "TASK_RUNTIME_OUTCOME_UNKNOWN"},
	} {
		delegationTestFailure(t, RuntimeFailure(c.err), c.code)
	}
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

func (p *runtimeTestObserved) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, _ func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	p.observed++
	return p.Dispatch(ctx, d, progress)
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
		delegationTestFailure(t, err, c.code)
	}
}

func TestComposeBuildsOneOwnedServiceOnOneRoute(t *testing.T) {
	f, in := runtimeTestComposition(t)
	provider := &runtimeTestObserved{delegationTestProvider: f.provider}
	var delivery peer.Delivery
	in.Provider, in.Delivery = provider, delivery
	r, err := Compose(in)
	if err != nil || r.Service() == nil || r.Control() == nil || r.Observation() == nil || r.Admission() == nil {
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
	var absent *Runtime
	if absent.Service() != nil || absent.Control() != nil || absent.Observation() != nil || absent.Admission() != nil {
		t.Fatal("absent runtime published a facade")
	}
}

func TestCheckSelectionAndHostRefuseBeforeConstruction(t *testing.T) {
	_, in := runtimeTestComposition(t)
	scope := admissionScope(in.Route.Selection())
	if err := CheckSelection(in.Route, in.Binding, in.Binding, scope); err != nil {
		t.Fatal(err)
	}
	other := in.Binding
	other.Model = "other"
	delegationTestFailure(t, CheckSelection(in.Route, in.Binding, other, scope), "TASK_RUNTIME_IDENTITY_MISMATCH")
	scope.TaskEpoch++
	delegationTestFailure(t, CheckSelection(in.Route, in.Binding, in.Binding, scope), "TASK_RUNTIME_IDENTITY_MISMATCH")
	if err := CheckHost(&delegationTestProvider{}, 1); err != nil {
		t.Fatal(err)
	}
	var typed *delegationTestProvider
	delegationTestFailure(t, CheckHost(1, typed), "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
}

// hostTestRoute is a turn's route that also publishes launch reservations.
type hostTestRoute struct {
	repo.SelectedJournal
	repo.SelectedReservation
}

func (r hostTestRoute) Selection() task.CurrentBinding { return r.SelectedJournal.Selection() }

// hostTestJournal is a route without that publication.
type hostTestJournal struct{ repo.SelectedJournal }

func TestHostSelectsTheReservationThenChecksThenComposes(t *testing.T) {
	_, in := runtimeTestComposition(t)
	var (
		asked    []string
		journals []repo.SelectedReservation
		held     client.Provider
	)
	route := &hostTestRoute{SelectedJournal: in.Route}
	durable := &delegationTestProvider{}
	explicit := &delegationTestProvider{}
	composed := &delegationTestProvider{}
	refused := Refuse("TASK_RUNTIME_RESERVATION_UNAVAILABLE")
	base := Host[string, client.Provider]{
		Durable: func(journal repo.SelectedReservation) (client.Provider, error) {
			asked, journals = append(asked, "durable"), append(journals, journal)
			return durable, nil
		},
		Prerequisites: []any{1, "present"},
		Compose: func(selected, operation string, reservations client.Provider) (client.Provider, error) {
			asked, held = append(asked, "compose "+selected+" "+operation), reservations
			return composed, nil
		},
	}
	ask := func(h Host[string, client.Provider], turn repo.SelectedJournal) (client.Provider, error) {
		asked, journals, held = nil, nil, nil
		return h.Provider("selected", "operation", turn)
	}
	got, err := ask(base, route)
	if err != nil || got != client.Provider(composed) || held != client.Provider(durable) || journals[0] != repo.SelectedReservation(route) || !slices.Equal(asked, []string{"durable", "compose selected operation"}) {
		t.Fatal(got, err, asked, journals)
	}
	// A route without reservations hands the default nothing to open.
	if _, err := ask(base, hostTestJournal{in.Route}); err != nil || len(journals) != 1 || journals[0] != nil {
		t.Fatal(err, journals)
	}
	chosen := base
	chosen.Reservations = explicit
	if _, err := ask(chosen, route); err != nil || held != client.Provider(explicit) || !slices.Equal(asked, []string{"compose selected operation"}) {
		t.Fatal(err, asked)
	}
	// A typed nil is an invalid choice, never replaced by the route's own.
	var typed *delegationTestProvider
	chosen.Reservations = typed
	got, err = ask(chosen, route)
	if got != nil || asked != nil {
		t.Fatal(got, asked)
	}
	delegationTestFailure(t, err, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
	incomplete := base
	incomplete.Prerequisites = []any{1, typed}
	got, err = ask(incomplete, route)
	if got != nil || !slices.Equal(asked, []string{"durable"}) {
		t.Fatal(got, asked)
	}
	delegationTestFailure(t, err, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
	// The default's own refusal comes first and unchanged.
	unopened := incomplete
	unopened.Durable = func(repo.SelectedReservation) (client.Provider, error) { return nil, refused }
	if got, err = ask(unopened, route); got != nil || err != refused {
		t.Fatal(got, err)
	}
	failing := base
	failing.Compose = func(string, string, client.Provider) (client.Provider, error) { return typed, task.ErrInvalid }
	got, err = ask(failing, route)
	if got != nil {
		t.Fatal("failed composition published a provider", got)
	}
	delegationTestFailure(t, err, "TASK_RUNTIME_INPUT_INVALID")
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
		delegationTestFailure(t, err, c.code)
	}
}

func TestOpenAsksTheSelectedInvocationInOrder(t *testing.T) {
	in, composed := openTestInputs(t)
	in.Binding.Provider, in.Codex = task.Claude, nil
	scope := admissionScope(in.Route.Selection())
	unknown := &Failure{"TASK_RUNTIME_OUTCOME_UNKNOWN"}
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
		delegationTestFailure(t, err, c.code)
		if name == "native" && err != error(unknown) {
			t.Fatal("native refusal was classified again", err)
		}
	}
	provider := &delegationTestProvider{binding: in.Binding}
	in.Claude = &openTestClaude{binding: in.Binding, scope: scope, native: 1, provider: provider}
	if r, err := Open(in, composed.Fingerprint, composed.Progress); err != nil || r.Control() == nil {
		t.Fatal(r, err)
	}
}

func TestChosenKeepsAnExplicitPortAndATypedNil(t *testing.T) {
	builds := 0
	build := func() (client.Provider, error) { builds++; return &delegationTestProvider{}, nil }
	var typed *delegationTestProvider
	if got, err := Chosen(client.Provider(typed), build); err != nil || got != client.Provider(typed) || builds != 0 {
		t.Fatal("invalid explicit port selected another owner", got, err)
	}
	if got, err := Chosen(client.Provider(nil), build); err != nil || got == nil || builds != 1 {
		t.Fatal(got, err)
	}
}

func TestRefuseIsTheCompositionRefusal(t *testing.T) {
	delegationTestFailure(t, Refuse("TASK_RUNTIME_UNAVAILABLE"), "TASK_RUNTIME_UNAVAILABLE")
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
	delegationTestFailure(t, err, "TASK_RUNTIME_INPUT_INVALID")
}

// Only a refusal that stands alone and is not of an unknown outcome is plain.
func TestRefusedIsOnlyAPlainRefusal(t *testing.T) {
	for err, want := range map[error]bool{
		RuntimeFailure(task.ErrUnavailable):                                    true,
		RuntimeFailure(task.ErrIdentity):                                       true,
		Refuse("TASK_RUNTIME_INPUT_INVALID"):                                   true,
		RuntimeFailure(task.ErrUnknown):                                        false,
		errors.Join(Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE"), task.ErrUnknown): false,
		task.ErrState: false,
	} {
		if Refused(err) != want {
			t.Fatal(err, "told", !want)
		}
	}
	if Refused(nil) {
		t.Fatal("no failure was called a refusal")
	}
}
