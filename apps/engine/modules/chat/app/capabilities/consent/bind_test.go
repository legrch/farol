package consent

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var original = turn.TurnBinding{
	ProfileID:         "profile",
	BackendGeneration: "backend",
	OwnerID:           "owner",
	SessionID:         "session",
	TaskID:            "task",
	TaskEpoch:         1,
	ParticipantID:     "participant",
	TurnID:            "turn",
	OperationID:       "operation",
	TurnGeneration:    1,
}

// current is one dispatch capability: a snapshot and the exact live binding.
type current struct {
	trace    *[]string
	live     turn.TurnBinding
	snapshot error
}

func (c current) AccountSnapshot(context.Context) (approval.AccountObservation, error) {
	*c.trace = append(*c.trace, "snapshot")
	return observation, c.snapshot
}

func (c current) WithCurrent(_ context.Context, inspect func(turn.TurnBinding) error) error {
	*c.trace = append(*c.trace, "chat+")
	defer func() { *c.trace = append(*c.trace, "chat-") }()
	return inspect(c.live)
}

// bind builds a guard as the service of the live turns does.
func bind(by *Capability, account *capabilityport.ApprovedAccount, binding turn.TurnBinding, selected string, model capabilityport.CapturedModel) (capabilityport.SendGuard, error) {
	return by.Bind(capabilityport.BindConversationCommand{
		Account:  account,
		Original: binding,
		Selected: selected,
		Model:    model,
	})
}

func consented(t *testing.T, by *Capability, trace *[]string, principal string, model capabilityport.CapturedModel) capabilityport.SendGuard {
	t.Helper()
	a := approved
	a.PrincipalKey = principal
	c, err := bind(by, &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    trace,
			approval: a,
		},
		ApprovalID: "approval",
	}, original, "principal", model)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAuthorizeReadsTheSnapshotThenNestsAccountAndChat(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	by := New(m)
	c := consented(t, by, &trace, "principal", capture(t, by, &trace, &clock{now: 1}))
	trace = trace[:0]
	if err := c.Authorize(context.Background(), current{
		trace: &trace,
		live:  original,
	}); err != nil {
		t.Fatal(err)
	}
	// The snapshot precedes the account gate; the final model check runs inside
	// the Chat guard.
	if got := strings.Join(trace, " "); got != "snapshot account+ correlate chat+ recheck chat- account-" {
		t.Fatal("lock order", got)
	}
}

func TestAuthorizeFollowsOnlyTheSameConversation(t *testing.T) {
	trace := []string{}
	c := consented(t, New(nil), &trace, "principal", nil)
	successor := original
	successor.TurnGeneration, successor.OperationID, successor.TurnID = 2, "next", "turn-2"
	if err := c.Authorize(context.Background(), current{
		trace: &trace,
		live:  successor,
	}); err != nil {
		t.Fatal("successor turn", err)
	}
	for name, cross := range map[string]func(*turn.TurnBinding){
		"profile":     func(b *turn.TurnBinding) { b.ProfileID = "other" },
		"backend":     func(b *turn.TurnBinding) { b.BackendGeneration = "other" },
		"owner":       func(b *turn.TurnBinding) { b.OwnerID = "other" },
		"session":     func(b *turn.TurnBinding) { b.SessionID = "other" },
		"task":        func(b *turn.TurnBinding) { b.TaskID = "other" },
		"epoch":       func(b *turn.TurnBinding) { b.TaskEpoch = 2 },
		"participant": func(b *turn.TurnBinding) { b.ParticipantID = "other" },
		"generation":  func(b *turn.TurnBinding) { b.TurnGeneration = 1 },
		"operation":   func(b *turn.TurnBinding) { b.OperationID = original.OperationID },
	} {
		live := successor
		cross(&live)
		if err := c.Authorize(context.Background(), current{
			trace: &trace,
			live:  live,
		}); err == nil || err.Error() != "chat_account_conversation_crossed" {
			t.Fatal(name, err)
		}
	}
}

func TestBindAndAuthorizeRefuseWhatTheyCannotBind(t *testing.T) {
	trace := []string{}
	account := &capabilityport.ApprovedAccount{
		Grant:      grant{trace: &trace},
		ApprovalID: "approval",
	}
	zeroEpoch, zeroGeneration := original, original
	zeroEpoch.TaskEpoch, zeroGeneration.TurnGeneration = 0, 0
	by := New(nil)
	for name, call := range map[string]func() (capabilityport.SendGuard, error){
		"account": func() (capabilityport.SendGuard, error) { return bind(by, nil, original, "principal", nil) },
		"grant": func() (capabilityport.SendGuard, error) {
			return bind(by, &capabilityport.ApprovedAccount{ApprovalID: "approval"}, original, "principal", nil)
		},
		"approval": func() (capabilityport.SendGuard, error) {
			return bind(by, &capabilityport.ApprovedAccount{Grant: grant{}}, original, "principal", nil)
		},
		"selected":   func() (capabilityport.SendGuard, error) { return bind(by, account, original, "", nil) },
		"epoch":      func() (capabilityport.SendGuard, error) { return bind(by, account, zeroEpoch, "principal", nil) },
		"generation": func() (capabilityport.SendGuard, error) { return bind(by, account, zeroGeneration, "principal", nil) },
	} {
		if c, err := call(); c != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, c, err)
		}
	}
	c := consented(t, New(nil), &trace, "principal", nil)
	live := current{
		trace: &trace,
		live:  original,
	}
	for name, authorize := range map[string]func() error{
		"receiver":   func() error { return (*sendGuard)(nil).Authorize(context.Background(), live) },
		"context":    func() error { return c.Authorize(nil, live) },
		"capability": func() error { return c.Authorize(context.Background(), nil) },
		"empty":      func() error { return (&sendGuard{}).Authorize(context.Background(), live) },
	} {
		if err := authorize(); err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, err)
		}
	}
	if len(trace) != 0 {
		t.Fatal("a refused capability reached an owner", trace)
	}
	if err := c.Authorize(context.Background(), current{
		trace:    &trace,
		snapshot: errors.New("gone"),
	}); err == nil || err.Error() != "chat_account_unavailable" {
		t.Fatal(err)
	}
	crossed := consented(t, New(nil), &trace, "another-account", nil)
	trace = trace[:0]
	if err := crossed.Authorize(context.Background(), live); err == nil || err.Error() != "chat_account_selection_crossed" || strings.Contains(strings.Join(trace, " "), "chat+") {
		t.Fatal("another account entered the Chat guard", err, trace)
	}
}

// chatOwner is a Chat owner that calls the live check once per step, running the
// step first: a step is what happens while the owner's gate is not yet held.
type chatOwner struct {
	current
	observed approval.AccountObservation
	steps    []func()
	results  *[]error
	answer   error
}

func (c chatOwner) AccountSnapshot(context.Context) (approval.AccountObservation, error) {
	return c.observed, nil
}

func (c chatOwner) WithCurrent(_ context.Context, inspect func(turn.TurnBinding) error) error {
	for _, step := range c.steps {
		step()
		*c.results = append(*c.results, inspect(c.live))
	}
	if c.answer != nil {
		return c.answer
	}
	if len(*c.results) == 0 {
		return nil
	}
	return (*c.results)[len(*c.results)-1]
}

func TestAuthorizeSpendsFreshnessWhileWaitingForTheChatGate(t *testing.T) {
	trace, results := []string{}, []error{}
	now := &clock{now: 1}
	m := &models{
		trace:   &trace,
		expires: 10,
	}
	by := New(m)
	c := consented(t, by, &trace, "principal", capture(t, by, &trace, now))
	later := observation
	later.ObservedAtMillis = 2
	err := c.Authorize(context.Background(), chatOwner{
		current: current{
			trace: &trace,
			live:  original,
		},
		observed: later,
		steps:    []func(){func() { now.now = 10 }},
		results:  &results,
	})
	if err != errExpired || m.recheckAt != 10 {
		t.Fatal("the gate wait did not count against freshness", err, m.recheckAt)
	}
	// The dispatch is correlated with the observation it was read with; the
	// final check judges that same mapping and never a fresher observation.
	if len(m.observed) != 2 || m.observed[1] != later {
		t.Fatal("correlation left the observation of this dispatch", m.observed)
	}
}

func TestAuthorizeJudgesEveryCallOfTheCheck(t *testing.T) {
	trace, results := []string{}, []error{}
	now := &clock{now: 1}
	m := &models{
		trace:   &trace,
		expires: 10,
	}
	by := New(m)
	c := consented(t, by, &trace, "principal", capture(t, by, &trace, now))
	live := current{
		trace: &trace,
		live:  original,
	}
	// An owner that never calls the check gets no recheck, and its own answer
	// comes back unchanged.
	refused := errors.New("owner refused")
	for _, answer := range []error{nil, refused} {
		if err := c.Authorize(context.Background(), chatOwner{
			current:  live,
			observed: observation,
			results:  &results,
			answer:   answer,
		}); err != answer || len(m.rechecked) != 0 {
			t.Fatal("unrequested check", err, m.rechecked)
		}
	}
	err := c.Authorize(context.Background(), chatOwner{
		current:  live,
		observed: observation,
		steps:    []func(){func() {}, func() { now.now = 10 }},
		results:  &results,
	})
	if err != errExpired || len(results) != 2 || results[0] != nil || results[1] != errExpired || len(m.rechecked) != 2 {
		t.Fatal("a repeated check reused the first answer", err, results, m.rechecked)
	}
}

func TestAuthorizeRefusesACrossedModelBeforeTheChatGuard(t *testing.T) {
	trace := []string{}
	first := resolved(t, 1, selection.Yes)
	replaced := approved
	replaced.Revision++
	revoked := errors.New("revoked grant")
	for name, c := range map[string]struct {
		next  selection.Resolved
		grant grant
		want  string
	}{
		"approval": {next: first, grant: grant{approval: replaced}, want: "chat_model_approval_crossed"},
		"selection": {
			next:  resolved(t, 2, selection.Yes),
			grant: grant{approval: approved},
			want:  "chat_model_selection_crossed",
		},
		"revoked": {
			next: first,
			grant: grant{
				approval: approved,
				refuse:   revoked,
			},
			want: revoked.Error(),
		},
	} {
		by := New(&models{
			trace:    &trace,
			resolved: []selection.Resolved{first, c.next},
		})
		model := capture(t, by, &trace, &clock{now: 1})
		c.grant.trace = &trace
		conversation, err := bind(by, &capabilityport.ApprovedAccount{
			Grant:      c.grant,
			ApprovalID: "approval",
		}, original, "principal", model)
		if err != nil {
			t.Fatal(name, err)
		}
		trace = trace[:0]
		if err := conversation.Authorize(context.Background(), current{
			trace: &trace,
			live:  original,
		}); err == nil || err.Error() != c.want || strings.Contains(strings.Join(trace, " "), "chat+") {
			t.Fatal(name, err, trace)
		}
	}
}

func TestConversationsKeepTheirOwnCapture(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	shared := New(m)
	account := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    &trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	clocks := map[string]*clock{
		"first":  {now: 1},
		"second": {now: 2},
	}
	captured := map[string]capabilityport.CapturedModel{}
	for _, name := range []string{"first", "second"} {
		model, err := shared.Capture(context.Background(), capabilityport.CaptureModelCommand{
			Account:     account,
			Capture:     selection.Capture{Selection: selection.Selection{ModelID: name}},
			Observation: observation,
			Clock:       clocks[name],
		})
		if err != nil {
			t.Fatal(name, err)
		}
		captured[name] = model
	}
	// Both are bound only after both captures, so a capture the capability had
	// kept could not serve both.
	guards := map[string]capabilityport.SendGuard{}
	for name, model := range captured {
		guard, err := shared.Bind(capabilityport.BindConversationCommand{
			Account:  account,
			Original: original,
			Selected: "principal",
			Model:    model,
		})
		if err != nil {
			t.Fatal(name, err)
		}
		guards[name] = guard
	}
	for _, name := range []string{"first", "second", "first"} {
		m.rechecked = nil
		if err := guards[name].Authorize(context.Background(), current{
			trace: &trace,
			live:  original,
		}); err != nil || len(m.rechecked) != 1 || m.rechecked[0] != name || m.recheckAt != clocks[name].now {
			t.Fatal("a conversation used another capture", name, err, m.rechecked, m.recheckAt)
		}
	}
}

// foreign is another implementation of the opaque capture, and wrapped one that
// carries a real capture inside it.
type foreign struct{}

type wrapped struct {
	*capturedModel
}

// Only no value at all means that there is no model to recheck.
func TestBindRefusesACaptureItDidNotMake(t *testing.T) {
	trace := []string{}
	m := &models{trace: &trace}
	account := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    &trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	by := New(m)
	real := capture(t, by, &trace, &clock{now: 1})
	for name, model := range map[string]capabilityport.CapturedModel{
		"typed nil": (*capturedModel)(nil),
		"foreign":   foreign{},
		"pointer":   &foreign{},
		"wrapped":   wrapped{real},
		"value":     capturedModel{},
		"text":      "model",
	} {
		if guard, err := bind(by, account, original, "principal", model); guard != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, guard, err)
		}
	}
	trace = trace[:0]
	if err := consented(t, by, &trace, "principal", nil).Authorize(context.Background(), current{
		trace: &trace,
		live:  original,
	}); err != nil || strings.Join(trace, " ") != "snapshot account+ chat+ chat- account-" {
		t.Fatal("a conversation without a model was rechecked", err, trace)
	}
}

// A capture carries the model policy it was made under, so only the capability
// that made it binds it.
func TestBindRefusesACaptureAnotherCapabilityMade(t *testing.T) {
	trace := []string{}
	account := &capabilityport.ApprovedAccount{
		Grant: grant{
			trace:    &trace,
			approval: approved,
		},
		ApprovalID: "approval",
	}
	mine := New(&models{trace: &trace})
	other := New(&models{
		trace:   &trace,
		expires: 10,
	})
	taken := capture(t, mine, &trace, &clock{now: 1})
	for name, c := range map[string]struct {
		by    *Capability
		model capabilityport.CapturedModel
	}{
		"another instance":             {other, taken},
		"zero capture":                 {mine, &capturedModel{}},
		"nil capability":               {nil, nil},
		"nil capability, zero capture": {nil, &capturedModel{}},
		"nil capability, capture":      {nil, taken},
	} {
		if guard, err := bind(c.by, account, original, "principal", c.model); guard != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
			t.Fatal(name, guard, err)
		}
	}
	if guard, err := bind(mine, account, original, "principal", taken); guard == nil || err != nil {
		t.Fatal("the issuer refused its own capture", err)
	}
}
