package consent

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

var (
	approved = account.Approval{
		ApprovalID:   "approval",
		Revision:     1,
		PrincipalKey: "principal",
	}
	observation = approval.AccountObservation{
		PrincipalKey:     "principal",
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
)

type grant struct {
	trace    *[]string
	approval account.Approval
	refuse   error
}

func (g grant) WithCurrent(_ context.Context, _ capabilityport.WithCurrentParams, inspect func(account.Approval) error) error {
	*g.trace = append(*g.trace, "account+")
	defer func() { *g.trace = append(*g.trace, "account-") }()
	if g.refuse != nil {
		return g.refuse
	}
	return inspect(g.approval)
}

type clock struct {
	now uint64
}

func (c *clock) NowMillis() uint64 { return c.now }

// models hands out one mapping per correlation and remembers when its final
// recheck was judged.
type models struct {
	trace     *[]string
	resolved  []selection.Resolved
	calls     int
	refuse    error
	empty     bool
	stale     error
	recheckAt uint64
	// expires makes a mapping stale from that instant on; zero never does.
	expires uint64
	// observed lists the observation of every correlation, rechecked the
	// selection behind every final check.
	observed  []approval.AccountObservation
	rechecked []string
}

var errExpired = errors.New("expired observation")

func (m *models) Correlate(params clientport.CorrelateParams) (clientport.BrowserModel, error) {
	*m.trace = append(*m.trace, "correlate")
	m.observed = append(m.observed, params.Observation)
	if m.refuse != nil || m.empty {
		return nil, m.refuse
	}
	out := &mapping{
		models:   m,
		selected: params.Capture.Selection.ModelID,
	}
	if m.calls < len(m.resolved) {
		out.resolved = m.resolved[m.calls]
	}
	m.calls++
	return out, nil
}

type mapping struct {
	models   *models
	resolved selection.Resolved
	selected string
}

func (m *mapping) Resolved() selection.Resolved { return m.resolved }
func (m *mapping) Recheck(now uint64) error {
	*m.models.trace = append(*m.models.trace, "recheck")
	m.models.recheckAt = now
	m.models.rechecked = append(m.models.rechecked, m.selected)
	if m.models.expires != 0 && now >= m.models.expires {
		return errExpired
	}
	return m.models.stale
}

// resolved selects through the domain resolver, the only source of a value.
func resolved(t *testing.T, epoch uint64, toolsKnowledge selection.Knowledge) selection.Resolved {
	t.Helper()
	scope := selection.Scope{
		AccountID: "principal",
		Route: selection.Route{
			Provider: "farol",
			Backend:  selection.BrowserChat,
			Billing:  selection.Plan,
		},
	}
	out, err := selection.Resolve(selection.Snapshot{
		Scope:            scope,
		Epoch:            epoch,
		Revision:         "revision",
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
		Source:           selection.Browser,
		Complete:         true,
		Entries: []selection.Entry{{
			Slug:        "model",
			DisplayName: "model",
			Capabilities: selection.Capabilities{
				Text:       selection.Yes,
				Image:      selection.Unknown,
				Tools:      toolsKnowledge,
				Revision:   "capability",
				Provenance: "test",
			},
		}},
	},
		scope, 1, selection.Request{Slug: "model"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// take captures a model as the start of a conversation does.
func take(ctx context.Context, by *Capability, principal *capabilityport.ApprovedAccount, now clientport.AccountClock) (capabilityport.CapturedModel, error) {
	return by.Capture(ctx, capabilityport.CaptureModelParams{
		Account:     principal,
		Observation: observation,
		Clock:       now,
	})
}

// capture takes a model under the capability that will have to bind it.
func capture(t *testing.T, by *Capability, trace *[]string, now *clock) *capturedModel {
	t.Helper()
	principal := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	out, err := take(context.Background(), by, principal, now)
	model, ok := out.(*capturedModel)
	if err != nil || !ok {
		t.Fatal(out, err)
	}
	return model
}

func TestCaptureCorrelatesUnderTheAccountGate(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	out := capture(t, New(m), m.trace, &clock{now: 1})
	if out.approval != approved || !slices.Equal(m.observed, []approval.AccountObservation{observation}) || out.original == nil {
		t.Fatal("captured facts", out)
	}
	if got := len(trace); got != 3 || trace[0] != "account+" || trace[1] != "correlate" || trace[2] != "account-" {
		t.Fatal("correlation left the account gate", trace)
	}
}

func TestCaptureRefusesMissingCollaboratorsAndKeepsTheOwnerError(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	principal := &capabilityport.ApprovedAccount{
		Grant:      grant{trace: &trace},
		ApprovalID: "approval",
	}
	by := New(m)
	for name, call := range map[string]func() (capabilityport.CapturedModel, error){
		"context": func() (capabilityport.CapturedModel, error) { return take(nil, by, principal, &clock{}) },
		"models": func() (capabilityport.CapturedModel, error) {
			return take(context.Background(), New(nil), principal, &clock{})
		},
		"account": func() (capabilityport.CapturedModel, error) { return take(context.Background(), by, nil, &clock{}) },
		"grant": func() (capabilityport.CapturedModel, error) {
			return take(context.Background(), by, &capabilityport.ApprovedAccount{}, &clock{})
		},
		"clock": func() (capabilityport.CapturedModel, error) { return take(context.Background(), by, principal, nil) },
		"capability": func() (capabilityport.CapturedModel, error) {
			return (*Capability)(nil).Capture(context.Background(), capabilityport.CaptureModelParams{
				Account:     principal,
				Observation: observation,
				Clock:       &clock{},
			})
		},
	} {
		// The interface itself is compared: a typed nil would not be nil.
		if out, err := call(); out != nil || err == nil || err.Error() != "chat_model_capture_invalid" {
			t.Fatal(name, out, err)
		}
	}
	refused := errors.New("account refused")
	denied := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:  &trace,
			refuse: refused,
		},
		ApprovalID: "approval",
	}
	if out, err := take(context.Background(), by, denied, &clock{}); out != nil || err != refused {
		t.Fatal("owner refusal changed", out, err)
	}
	m.refuse = errors.New("unmapped")
	if out, err := take(context.Background(), by, principal, &clock{}); out != nil || err != m.refuse {
		t.Fatal("correlation failure changed", out, err)
	}
}

func TestDispatchKeepsTheCapturedSelectionAndRechecksLast(t *testing.T) {
	trace := []string{}
	same := resolved(t, 1, selection.Yes)
	now := &clock{now: 1}
	m := &models{
		trace:    &trace,
		resolved: []selection.Resolved{same, same},
	}
	captured := capture(t, New(m), m.trace, now)
	check, err := captured.Dispatch(DispatchParams{
		Approval:    approved,
		Observation: observation,
	})
	if err != nil || m.recheckAt != 0 {
		t.Fatal("dispatch correlation", err, m.recheckAt)
	}
	now.now = 7
	if err := check(); err != nil || m.recheckAt != 7 {
		t.Fatal("final check did not read the clock at its own instant", err, m.recheckAt)
	}
	m.stale = errors.New("expired")
	if err := check(); err != m.stale {
		t.Fatal("final refusal changed", err)
	}
}

func TestDispatchRefusesACrossedApprovalOrSelection(t *testing.T) {
	trace := []string{}
	original := resolved(t, 1, selection.Yes)
	for name, next := range map[string]selection.Resolved{
		"pin":          resolved(t, 2, selection.Yes),
		"capabilities": resolved(t, 1, selection.No),
	} {
		captured := capture(t, New(&models{
			trace:    &trace,
			resolved: []selection.Resolved{original, next},
		}), &trace, &clock{now: 1})
		if check, err := captured.Dispatch(DispatchParams{
			Approval:    approved,
			Observation: observation,
		}); check != nil || err == nil || err.Error() != "chat_model_selection_crossed" {
			t.Fatal(name, err)
		}
	}
	m := &models{trace: &trace}
	captured := capture(t, New(m), m.trace, &clock{now: 1})
	replaced := approved
	replaced.Revision++
	calls := m.calls
	for name, dispatch := range map[string]func() (func() error, error){
		"replaced": func() (func() error, error) {
			return captured.Dispatch(DispatchParams{
				Approval:    replaced,
				Observation: observation,
			})
		},
		"nil": func() (func() error, error) {
			return (*capturedModel)(nil).Dispatch(DispatchParams{
				Approval:    approved,
				Observation: observation,
			})
		},
	} {
		if check, err := dispatch(); check != nil || err == nil || err.Error() != "chat_model_approval_crossed" || m.calls != calls {
			t.Fatal(name, err)
		}
	}
	m.refuse = errors.New("unmapped")
	if check, err := captured.Dispatch(DispatchParams{
		Approval:    approved,
		Observation: observation,
	}); check != nil || err == nil || err.Error() != "chat_model_selection_crossed" {
		t.Fatal("correlation failure", err)
	}
}

func TestAnUnansweredCorrelationIsNeverAMapping(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	captured := capture(t, New(m), m.trace, &clock{now: 1})
	m.empty = true
	if check, err := captured.Dispatch(DispatchParams{
		Approval:    approved,
		Observation: observation,
	}); check != nil || err == nil || err.Error() != "chat_model_selection_crossed" {
		t.Fatal(err)
	}
	principal := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    &trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	if out, err := take(context.Background(), New(m), principal, &clock{now: 1}); out != nil || err == nil || err.Error() != "chat_model_capture_invalid" {
		t.Fatal(out, err)
	}
}
