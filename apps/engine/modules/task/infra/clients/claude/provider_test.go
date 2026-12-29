package claude

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	computerprocess "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/child"
	processpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/process"
)

type providerTestFixture struct {
	selection       Selection
	admits, checks  int
	lease           processpeer.Lease
	admitError      error
	recheck         func() (task.Capabilities, error)
	options         ProviderOptions
	dispatch        client.Dispatch
	progressRecords int
}

func providerTestNew() *providerTestFixture {
	f := &providerTestFixture{selection: fixtureSelection()}
	f.dispatch = fixtureDispatch(f.selection)
	f.lease = processpeer.Lease{Scope: f.selection.Scope, AuthorityID: f.selection.AdmissionID,
		Open: func() (*computerprocess.Contract, error) { return new(computerprocess.Contract), nil }}
	f.recheck = func() (task.Capabilities, error) {
		return task.Capabilities{Create: true, Resume: true, Continue: true, Message: true, Cancel: true}, nil
	}
	f.options = ProviderOptions{Selection: f.selection, OperationID: f.dispatch.Intent.OperationID,
		Clock: func() time.Time { return time.UnixMilli(1900000000000) },
		Admit: func(context.Context) (processpeer.Lease, error) { f.admits++; return f.lease, f.admitError },
		Recheck: func(_ context.Context, s Selection) (task.Capabilities, error) {
			f.checks++
			// The provider hands out its own copy of the mappings.
			s.Efforts[0] = EffortMapping{"changed", "low"}
			return f.recheck()
		}}
	return f
}
func (f *providerTestFixture) provider(t *testing.T) *Provider {
	t.Helper()
	p, err := NewProvider(f.options)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func (f *providerTestFixture) progress(task.Reference) error { f.progressRecords++; return nil }

func providerTestUnknown(t *testing.T, r task.Receipt, err error) {
	t.Helper()
	if !errors.Is(err, task.ErrUnknown) || r != (task.Receipt{State: task.Uncertain}) {
		t.Fatal("not unknown", r, err)
	}
}

func TestNewProviderIsLazyAndRefusesIncompleteComposition(t *testing.T) {
	for _, c := range []struct {
		edit func(*ProviderOptions)
		want error
	}{
		{func(o *ProviderOptions) { o.Admit = nil }, task.ErrUnavailable},
		{func(o *ProviderOptions) { o.Recheck = nil }, task.ErrUnavailable},
		{func(o *ProviderOptions) { o.Clock = nil }, task.ErrUnavailable},
		{func(o *ProviderOptions) { o.OperationID = "" }, task.ErrInvalid},
		{func(o *ProviderOptions) { o.Selection.SessionID = "other" }, task.ErrInvalid},
		{func(o *ProviderOptions) { o.Selection.Efforts = nil }, task.ErrUnsupported},
	} {
		f := providerTestNew()
		c.edit(&f.options)
		if p, err := NewProvider(f.options); p != nil || !errors.Is(err, c.want) {
			t.Fatal(p, err, c.want)
		}
	}
	f := providerTestNew()
	p := f.provider(t)
	f.options.Selection.Efforts[0] = EffortMapping{"changed", "low"}
	if f.admits != 0 || f.checks != 0 || p.selection.Efforts[0].Requested != "high" {
		t.Fatal("construction qualified, admitted or kept the caller's slice")
	}
}

func TestProviderRefusesBeforeSelectingAHost(t *testing.T) {
	f := providerTestNew()
	p := f.provider(t)
	ctx := context.Background()
	other := f.selection.Binding
	other.Model = "other"
	if _, err := p.Supports(ctx, other); !errors.Is(err, task.ErrIdentity) || f.checks != 0 {
		t.Fatal("foreign binding qualified", err)
	}
	f.selection.ExactResume, f.options.Selection.ExactResume = false, false
	if caps, err := f.provider(t).Supports(ctx, f.selection.Binding); err != nil || caps != (task.Capabilities{Create: true}) {
		t.Fatal("unselected resume or an active control advertised", caps, err)
	}
	caps, err := p.Supports(ctx, f.selection.Binding)
	if err != nil || caps != (task.Capabilities{Create: true, Resume: true}) || f.admits != 0 || p.selection.Efforts[0].Requested != "high" {
		t.Fatal("qualification admitted, widened or changed the selection", caps, err)
	}
	if _, err = p.Observe(ctx, f.selection.Binding, task.Reference{}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("observed without a host", err)
	}
	refused := func(code string, r task.Receipt, err error) {
		t.Helper()
		if err != nil || r != (task.Receipt{State: task.Rejected, Code: code}) {
			t.Fatal(r, err, "want", code)
		}
	}
	r, err := p.Dispatch(ctx, f.dispatch, nil)
	refused("CLAUDE_TASK_IDENTITY_MISMATCH", r, err)
	foreign := f.dispatch
	foreign.Intent.OperationID = "foreign"
	r, err = p.Dispatch(ctx, foreign, f.progress)
	refused("CLAUDE_TASK_IDENTITY_MISMATCH", r, err)
	empty := f.dispatch
	empty.Message = " "
	r, err = p.Dispatch(ctx, empty, f.progress)
	refused("CLAUDE_TASK_SELECTION_REFUSED", r, err)
	r, err = p.DispatchObserved(ctx, f.dispatch, f.progress, nil)
	refused("CLAUDE_TASK_INVALID", r, err)
	if f.admits != 0 {
		t.Fatal("refusal admitted a lease")
	}
}

func TestProviderKeepsAFailedSelectionUnknown(t *testing.T) {
	ctx := context.Background()
	foreignScope, foreignAuthority := providerTestNew(), providerTestNew()
	foreignScope.lease.Scope.TurnID = "another-turn"
	foreignAuthority.lease.AuthorityID = "another-authority"
	refused, panicked, unqualified, unsupported, closed := providerTestNew(), providerTestNew(), providerTestNew(), providerTestNew(), providerTestNew()
	refused.admitError = errors.New("private")
	panicked.options.Admit = func(context.Context) (processpeer.Lease, error) { panicked.admits++; panic("issuer") }
	unqualified.recheck = func() (task.Capabilities, error) { panic("qualifier") }
	unsupported.recheck = func() (task.Capabilities, error) { return task.Capabilities{Resume: true}, nil }
	closed.lease.Open = nil
	opened := false
	for _, f := range []*providerTestFixture{foreignScope, foreignAuthority} {
		f.lease.Open = func() (*computerprocess.Contract, error) { opened = true; return new(computerprocess.Contract), nil }
	}
	for name, c := range map[string]struct {
		f      *providerTestFixture
		admits int
	}{
		"foreign scope": {foreignScope, 1}, "foreign authority": {foreignAuthority, 1}, "issuer refusal": {refused, 1},
		"issuer panic": {panicked, 1}, "qualifier panic": {unqualified, 0}, "unsupported action": {unsupported, 0}, "closed lease": {closed, 1},
	} {
		p := c.f.provider(t)
		r, err := p.Dispatch(ctx, c.f.dispatch, c.f.progress)
		providerTestUnknown(t, r, err)
		r, err = p.Dispatch(ctx, c.f.dispatch, c.f.progress)
		providerTestUnknown(t, r, err)
		if _, err = p.Supports(ctx, c.f.selection.Binding); !errors.Is(err, task.ErrUnknown) {
			t.Fatal(name, "failed selection qualified", err)
		}
		if _, err = p.Observe(ctx, c.f.selection.Binding, task.Reference{}); !errors.Is(err, task.ErrUnknown) {
			t.Fatal(name, "failed selection observed", err)
		}
		if c.f.admits != c.admits || c.f.progressRecords != 0 {
			t.Fatal(name, "selection was retried", c.f.admits)
		}
	}
	if opened {
		t.Fatal("foreign lease reached process construction")
	}
}

func TestProviderIsUnknownWithoutItsMutexWhileSelecting(t *testing.T) {
	f := providerTestNew()
	entered, release := make(chan struct{}), make(chan struct{})
	f.options.Admit = func(context.Context) (processpeer.Lease, error) {
		f.admits++
		close(entered)
		<-release
		return processpeer.Lease{}, task.ErrUnavailable
	}
	p := f.provider(t)
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := p.Dispatch(ctx, f.dispatch, f.progress)
		done <- err
	}()
	<-entered
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if _, err := p.Supports(ctx, f.selection.Binding); !errors.Is(err, task.ErrUnknown) {
			t.Error("pending selection qualified", err)
		}
		if r, err := p.Dispatch(ctx, f.dispatch, f.progress); !errors.Is(err, task.ErrUnknown) || r.State != task.Uncertain {
			t.Error("pending selection dispatched", r, err)
		}
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("selection held the provider mutex")
	}
	close(release)
	if err := <-done; !errors.Is(err, task.ErrUnknown) || f.admits != 1 {
		t.Fatal(err, f.admits)
	}
}

func TestProviderRetainsOneHost(t *testing.T) {
	f := providerTestNew()
	p := f.provider(t)
	ctx := context.Background()
	record := func(context.Context, task.ExecutionEvent) error { return nil }
	// The zero process contract refuses preparation; the host still is retained.
	first, err := p.DispatchObserved(ctx, f.dispatch, f.progress, record)
	if err != nil || first.Code != "CLAUDE_TASK_PROCESS_REFUSED" || p.host == nil || f.admits != 1 {
		t.Fatal("no host retained", first, err)
	}
	host := p.host
	again, err := p.DispatchObserved(ctx, f.dispatch, f.progress, record)
	if err != nil || again != first || p.host != host || f.admits != 1 {
		t.Fatal("host or lease selected twice", first, again, err)
	}
	// The retained host now answers: it refuses an empty declaration that a
	// fresh qualification would merely report.
	f.recheck = func() (task.Capabilities, error) { return task.Capabilities{}, nil }
	if _, err = p.Supports(ctx, f.selection.Binding); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("retained host no longer answers", err)
	}
	if _, err = p.Observe(ctx, f.selection.Binding, task.Reference{}); err == nil {
		t.Fatal("unstarted host observed")
	}
}

type providerTestHost struct {
	selection Selection
	operation string
	route     repo.SelectedJournal
	err       error
}

func (h *providerTestHost) Provider(s Selection, operation string, route repo.SelectedJournal) (client.Provider, error) {
	h.selection, h.operation, h.route = s, operation, route
	return nil, h.err
}

func TestDeferredNamesAndChecksItsSelection(t *testing.T) {
	selection := fixtureSelection()
	d := &Deferred{Selection: selection, OperationID: "operation"}
	binding, scope := d.Selected()
	if binding != selection.Binding || scope != selection.Scope {
		t.Fatal(binding, scope)
	}
	if err := d.Check(); err != nil {
		t.Fatal(err)
	}
	d.Selection.SessionID = "other"
	if err := d.Check(); err != task.ErrInvalid {
		t.Fatal(err)
	}
}

func TestDeferredHoldsWhatCompositionGaveAndComposesOnItsRoute(t *testing.T) {
	selection := fixtureSelection()
	contract := new(computerprocess.Contract)
	broken := errors.New("broken")
	host := &providerTestHost{err: broken}
	d := &Deferred{Selection: selection, OperationID: "operation", Computer: contract, Process: host}
	native, held := d.Held()
	if native != any(host) || held != any(contract) {
		t.Fatal("held values replaced", native, held)
	}
	var absent Deferred
	if native, held = absent.Held(); native != nil || held.(*computerprocess.Contract) != nil {
		t.Fatal("absent host invented", native, held)
	}
	route := repo.SelectedJournal(nil)
	if _, err := d.Native(route); err != broken || host.operation != "operation" || host.selection.SessionID != selection.SessionID || host.route != route {
		t.Fatal(err, host)
	}
}

// A preselected contract is validated against this operation and never called.
func TestDeferredPreselectValidatesTheContract(t *testing.T) {
	d := &Deferred{Selection: fixtureSelection(), OperationID: "operation", Computer: new(computerprocess.Contract)}
	if err := d.Preselect(); err != nil {
		t.Fatal(err)
	}
	d.OperationID = ""
	if err := d.Preselect(); err != task.ErrInvalid {
		t.Fatal(err)
	}
	d.OperationID, d.Computer = "operation", nil
	if err := d.Preselect(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

func requireHostFailure(t *testing.T, err error, code string) {
	t.Helper()
	failure, ok := err.(*profilesvc.Failure)
	if !ok || failure.Code != code || err.Error() != code {
		t.Fatalf("error=%v want=%s", err, code)
	}
}

func TestHostPrerequisites(t *testing.T) {
	if err := checkHost(profilesvc.Refuse, &Provider{}, 1); err != nil {
		t.Fatal(err)
	}
	var typed *Provider
	requireHostFailure(t, checkHost(profilesvc.Refuse, 1, typed), "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
}

func TestHostSelectsTheReservationThenChecksThenComposes(t *testing.T) {
	type journal struct{ repo.SelectedJournal }
	var (
		asked    []string
		journals []repo.SelectedReservation
		held     client.Provider
	)
	route := &journal{}
	durable := &Provider{}
	explicit := &Provider{}
	composed := &Provider{}
	refused := profilesvc.Refuse("TASK_RUNTIME_RESERVATION_UNAVAILABLE")
	base := DeferredHost[client.Provider]{Refusals: child.Refusals{Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure},
		Durable: func(journal repo.SelectedReservation) (client.Provider, error) {
			asked, journals = append(asked, "durable"), append(journals, journal)
			return durable, nil
		},
		Prerequisites: []any{1, "present"},
		Compose: func(selected Selection, operation string, reservations client.Provider) (client.Provider, error) {
			asked, held = append(asked, "compose "+selected.RuntimeID+" "+operation), reservations
			return composed, nil
		},
	}
	ask := func(h DeferredHost[client.Provider], turn repo.SelectedJournal) (client.Provider, error) {
		asked, journals, held = nil, nil, nil
		return h.Provider(Selection{RuntimeID: "selected"}, "operation", turn)
	}
	got, err := ask(base, route)
	if err != nil || got != client.Provider(composed) || held != client.Provider(durable) || journals[0] != repo.SelectedReservation(route) || !slices.Equal(asked, []string{"durable", "compose selected operation"}) {
		t.Fatal(got, err, asked, journals)
	}
	chosen := base
	chosen.Reservations = explicit
	if _, err := ask(chosen, route); err != nil || held != client.Provider(explicit) || !slices.Equal(asked, []string{"compose selected operation"}) {
		t.Fatal(err, asked)
	}
	// A typed nil is an invalid choice, never replaced by the route's own.
	var typed *Provider
	chosen.Reservations = typed
	got, err = ask(chosen, route)
	if got != nil || asked != nil {
		t.Fatal(got, asked)
	}
	requireHostFailure(t, err, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
	incomplete := base
	incomplete.Prerequisites = []any{1, typed}
	got, err = ask(incomplete, route)
	if got != nil || !slices.Equal(asked, []string{"durable"}) {
		t.Fatal(got, asked)
	}
	requireHostFailure(t, err, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
	// The default's own refusal comes first and unchanged.
	unopened := incomplete
	unopened.Durable = func(repo.SelectedReservation) (client.Provider, error) { return nil, refused }
	if got, err = ask(unopened, route); got != nil || err != refused {
		t.Fatal(got, err)
	}
	failing := base
	failing.Compose = func(Selection, string, client.Provider) (client.Provider, error) { return typed, task.ErrInvalid }
	got, err = ask(failing, route)
	if got != nil {
		t.Fatal("failed composition published a provider", got)
	}
	requireHostFailure(t, err, "TASK_RUNTIME_INPUT_INVALID")
}

func TestChosenKeepsAnExplicitPortAndATypedNil(t *testing.T) {
	builds := 0
	build := func() (client.Provider, error) { builds++; return &Provider{}, nil }
	var typed *Provider
	if got, err := chosen(client.Provider(typed), build); err != nil || got != client.Provider(typed) || builds != 0 {
		t.Fatal("invalid explicit port selected another owner", got, err)
	}
	if got, err := chosen(client.Provider(nil), build); err != nil || got == nil || builds != 1 {
		t.Fatal(got, err)
	}
}
