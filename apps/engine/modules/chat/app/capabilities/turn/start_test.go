package turn

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// steps records the sequence and fails or cancels at one named step.
type steps struct {
	trace  []string
	fail   string
	empty  string
	cancel string
	stop   context.CancelFunc
	// with replaces the failure.
	with error
}

var errStep = errors.New("controlled step failure")

func (s *steps) enter(name string) error {
	s.trace = append(s.trace, name)
	if s.cancel == name {
		s.stop()
	}
	if s.fail == name {
		if s.with != nil {
			return s.with
		}
		return errStep
	}
	return nil
}

func (s *steps) Resolve(selection.TaskPolicy, selection.ModelRequest, []selection.BrowserProfile, string) (*selection.Capture, error) {
	if err := s.enter("resolve"); err != nil || s.empty == "resolve" {
		return nil, err
	}
	return &selection.Capture{
		Selection: selection.Selection{
			AccountID: "account",
			ModelID:   "model",
		},
		Resolution: selection.ModelResolution{
			TranslationID: "translation",
			Resolved:      selection.Selection{ModelID: "stale"},
		},
		Required: selection.RequiredControls{Model: true},
	}, nil
}

func (s *steps) Open(account.Scope, clientport.AccountClock) (capabilityport.AccountOwner, error) {
	if err := s.enter("open"); err != nil || s.empty == "open" {
		return nil, err
	}
	return s, nil
}

func (s *steps) Approve(_ context.Context, id string, revision uint64, _ approval.AccountObservation) (capabilityport.AccountGrant, error) {
	if err := s.enter("approve"); err != nil || s.empty == "approve" {
		return nil, err
	}
	if id != "approval" || revision != 0 {
		return nil, errors.New("unexpected approval arguments")
	}
	return s, nil
}

func (s *steps) WithCurrent(_ context.Context, _ account.Scope, _ string, _ approval.AccountObservation, inspect func(account.Approval) error) error {
	return inspect(account.Approval{})
}

func (s *steps) Correlate(selection.Capture, account.Approval, approval.AccountObservation, uint64) (clientport.BrowserModel, error) {
	if err := s.enter("capture"); err != nil || s.empty == "capture" {
		return nil, err
	}
	return correlated{}, nil
}

func (s *steps) NowMillis() uint64 { return 1 }

type correlated struct{}

func (correlated) Resolved() selection.Resolved { return selection.Resolved{} }
func (correlated) Recheck(uint64) error         { return nil }

// build is the service whose every port is s, and its one admission the last step.
func build(t *testing.T, s *steps, change ...func(*Deps)) *registry {
	t.Helper()
	r := newRegistry(t)
	r.chats.admitting = func() { r.chats.err = s.enter("admit") }
	parts := r.parts
	parts.Resolver, parts.Owners, parts.Consent, parts.Clock = s, s, consentcap.New(s), s
	parts.NewID = func() (string, error) {
		if err := s.enter("identify"); err != nil {
			return "", err
		}
		return "approval", nil
	}
	for _, c := range change {
		c(&parts)
	}
	service, err := New(parts)
	if err != nil {
		t.Fatal(err)
	}
	r.Capability = service
	return r
}

func run(t *testing.T, s *steps) (*capabilityport.StartedTurn, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.stop = cancel
	return build(t, s).Start(ctx, started("operation"))
}

const (
	approving = "resolve open identify approve capture"
	order     = approving + " identify identify identify identify admit"
)

func TestStartAdmitsOnlyAfterEveryEarlierStep(t *testing.T) {
	s := &steps{}
	r := build(t, s)
	out, err := r.Start(context.Background(), started("operation"))
	if err != nil || out == nil || out.Capture.Selection.ModelID != "model" || strings.Join(s.trace, " ") != order {
		t.Fatal(out, err, s.trace)
	}
	// What is admitted is the capture, under the guard of its approval.
	input := r.chats.inputs[0]
	if r.chats.calls[0] != "authorized" || r.chats.authorize == nil || input.Binding != out.Binding || input.Selection != out.Capture.Selection || input.Required != out.Capture.Required || input.Resolution.TranslationID != "translation" || input.Resolution.Resolved != out.Capture.Selection || r.entries[out.Handle].model == nil {
		t.Fatal("unexpected admission", input)
	}
}

// Only the resolution, an approval with a code of its own and the capture refuse:
// all three precede any admission.
func TestStartStopsAtTheFailedStepAndRefusesOnlyWhatIsKnown(t *testing.T) {
	for step, code := range map[string]string{
		"resolve":  errStep.Error(),
		"open":     "",
		"identify": "",
		"approve":  "",
		"capture":  "chat_start_model_capture_invalid",
		"admit":    "",
	} {
		s := &steps{fail: step}
		out, err := run(t, s)
		var refused *domain.TurnRefusal
		if out != nil || !errors.Is(err, errStep) || s.trace[len(s.trace)-1] != step || errors.As(err, &refused) != (code != "") || refused != nil && refused.Code != code || refused == nil && err != errStep {
			t.Fatal(step, out, err, s.trace)
		}
	}
	s := &steps{
		fail: "approve",
		with: domain.ApprovalCode("chat_account_refused"),
	}
	out, err := run(t, s)
	var refused *domain.TurnRefusal
	if out != nil || !errors.As(err, &refused) || refused.Code != "chat_account_refused" || !errors.Is(err, s.with) {
		t.Fatal(out, err)
	}
}

func TestStartCancellationAroundAdmissionIsUnconfirmed(t *testing.T) {
	for step, want := range map[string]string{
		"capture": approving,
		"admit":   order,
	} {
		s := &steps{cancel: step}
		out, err := run(t, s)
		if out != nil || err != errUnconfirmed || strings.Join(s.trace, " ") != want {
			t.Fatal(step, out, err, s.trace)
		}
	}
}

func TestStartStopsAtAPortThatAnsweredNothing(t *testing.T) {
	for _, step := range []string{"resolve", "open", "approve", "capture"} {
		s := &steps{empty: step}
		if out, err := run(t, s); out != nil || err == nil || errors.Is(err, errUnanswered) != (step != "capture") || s.trace[len(s.trace)-1] != step {
			t.Fatal(step, out, err, s.trace)
		}
	}
}

// silent answers a capture with neither a value nor an error, which the consent
// capability never does.
type silent struct {
	scriptedConsent
	asked capabilityport.CaptureModelCommand
}

func (s *silent) Capture(_ context.Context, cmd capabilityport.CaptureModelCommand) (capabilityport.CapturedModel, error) {
	s.asked = cmd
	return nil, nil
}

func TestStartNeverAdmitsAConversationItGotNoCaptureFor(t *testing.T) {
	s, consents := &steps{}, &silent{}
	r := build(t, s, func(d *Deps) { d.Consent = consents })
	cmd := started("operation")
	out, err := r.Start(context.Background(), cmd)
	var refused *domain.TurnRefusal
	if out != nil || !errors.As(err, &refused) || refused.Code != "chat_start_port_unanswered" || !errors.Is(err, errUnanswered) || strings.Join(s.trace, " ") != "resolve open identify approve" || r.retained(t) != 0 || !r.spent(t, "operation") {
		t.Fatal(out, err, s.trace)
	}
	// The capture is asked under the approval just minted and the facts it was
	// minted on.
	asked, scope := consents.asked, account.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
	}
	if asked.Account == nil || asked.Account.ApprovalID != "approval" || asked.Account.Grant != capabilityport.AccountGrant(s) || asked.Capture.Selection.ModelID != "model" || asked.Scope != scope || asked.Observation != cmd.Observation || asked.Clock != clientport.AccountClock(s) {
		t.Fatal("capture left the approved admission", asked)
	}
}

// Without a guard no Send of the conversation would be checked.
func TestStartNeverAdmitsAConversationItGotNoGuardFor(t *testing.T) {
	r, refused := newRegistry(t), errors.New("bind refused")
	for operation, bindErr := range map[string]error{
		"mute":     nil,
		"refusing": refused,
	} {
		*r.consent = scriptedConsent{
			mute:    true,
			bindErr: bindErr,
		}
		want := bindErr
		if want == nil {
			want = errAuthorizationInvalid
		}
		if out, err := r.Start(context.Background(), started(operation)); out != nil || err != want || len(r.chats.calls) != 0 || r.retained(t) != 0 {
			t.Fatal(out, err, r.chats.calls)
		}
	}
}
