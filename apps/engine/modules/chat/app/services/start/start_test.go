package start_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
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
}

var errStep = errors.New("controlled step failure")

func (s *steps) enter(name string) error {
	s.trace = append(s.trace, name)
	if s.cancel == name {
		s.stop()
	}
	if s.fail == name {
		return errStep
	}
	return nil
}

func (s *steps) Resolve(client.ModelPolicy, client.ModelRequest, []client.BrowserModelProfile, string) (*client.ModelSelectionCapture, error) {
	if err := s.enter("resolve"); err != nil || s.empty == "resolve" {
		return nil, err
	}
	return &client.ModelSelectionCapture{Selection: selection.Selection{ModelID: "model"}}, nil
}

func (s *steps) Open(client.AccountScope, client.AccountClock) (client.AccountOwner, error) {
	if err := s.enter("open"); err != nil || s.empty == "open" {
		return nil, err
	}
	return s, nil
}

func (s *steps) Approve(_ context.Context, id string, revision uint64, _ approval.AccountObservation) (client.AccountGrant, error) {
	if err := s.enter("approve"); err != nil || s.empty == "approve" {
		return nil, err
	}
	if id != "approval" || revision != 0 {
		return nil, errors.New("unexpected approval arguments")
	}
	return s, nil
}

func (s *steps) Revision(context.Context) (uint64, error)       { return 0, nil }
func (s *steps) Revoke(context.Context, uint64) (uint64, error) { return 0, nil }

func (s *steps) WithCurrent(_ context.Context, _ client.AccountScope, _ string, _ approval.AccountObservation, inspect func(client.AccountApproval) error) error {
	return inspect(client.AccountApproval{})
}

func (s *steps) Correlate(client.ModelSelectionCapture, client.AccountApproval, approval.AccountObservation, uint64) (client.BrowserModel, error) {
	if err := s.enter("capture"); err != nil || s.empty == "capture" {
		return nil, err
	}
	return model{}, nil
}

func (s *steps) Admit(_ context.Context, capture client.ModelSelectionCapture, account *start.Account) error {
	if err := s.enter("admit"); err != nil {
		return err
	}
	if capture.Selection.ModelID != "model" || account.Owner != client.AccountOwner(s) || account.Approved.ApprovalID != "approval" || account.Approved.Grant == nil || account.Model == nil {
		return errors.New("unexpected admission")
	}
	return nil
}

func (s *steps) NowMillis() uint64 { return 1 }

type model struct{}

func (model) Resolved() selection.Resolved { return selection.Resolved{} }
func (model) Recheck(uint64) error         { return nil }

func run(s *steps) (*start.StartResult, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.stop = cancel
	service := start.New(start.Dependencies{Resolver: s, Owners: s, Consent: consent.New(s), NewID: func() (string, error) {
		if err := s.enter("identify"); err != nil {
			return "", err
		}
		return "approval", nil
	}})
	return service.Start(ctx, start.StartCommand{Clock: s, Admission: s})
}

const order = "resolve open identify approve capture admit"

func TestStartAdmitsOnlyAfterEveryEarlierStep(t *testing.T) {
	s := &steps{}
	out, err := run(s)
	if err != nil || out == nil || out.Capture.Selection.ModelID != "model" || strings.Join(s.trace, " ") != order {
		t.Fatal(out, err, s.trace)
	}
}

func TestStartStopsAtTheFailedStepAndMarksOnlyRefusableStages(t *testing.T) {
	for _, c := range []struct {
		step  string
		stage start.Stage
	}{{"resolve", start.Resolving}, {"open", 0}, {"identify", 0}, {"approve", start.Approving}, {"capture", start.Capturing}, {"admit", 0}} {
		s := &steps{fail: c.step}
		out, err := run(s)
		var failure *start.Failure
		staged := errors.As(err, &failure)
		if out != nil || !errors.Is(err, errStep) || err.Error() != errStep.Error() || s.trace[len(s.trace)-1] != c.step || staged != (c.stage != 0) || staged && failure.Stage != c.stage {
			t.Fatal(c.step, out, err, s.trace)
		}
	}
}

func TestStartCancellationAroundAdmissionIsUnconfirmed(t *testing.T) {
	for step, want := range map[string]string{"capture": "resolve open identify approve capture", "admit": order} {
		s := &steps{cancel: step}
		out, err := run(s)
		var failure *start.Failure
		if out != nil || err != start.ErrUnconfirmed || errors.As(err, &failure) || strings.Join(s.trace, " ") != want {
			t.Fatal(step, out, err, s.trace)
		}
	}
}

func TestStartStopsAtAPortThatAnsweredNothing(t *testing.T) {
	for _, step := range []string{"resolve", "open", "approve", "capture"} {
		s := &steps{empty: step}
		if out, err := run(s); out != nil || err == nil || errors.Is(err, start.ErrUnanswered) != (step != "capture") || s.trace[len(s.trace)-1] != step {
			t.Fatal(step, out, err, s.trace)
		}
	}
}

// silent answers a capture with neither a value nor an error, which the consent
// capability never does.
type silent struct {
	asked capability.CaptureModelCommand
}

func (s *silent) Capture(_ context.Context, cmd capability.CaptureModelCommand) (capability.CapturedModel, error) {
	s.asked = cmd
	return nil, nil
}

func TestStartNeverAdmitsAConversationItGotNoCaptureFor(t *testing.T) {
	s, consents := &steps{}, &silent{}
	service := start.New(start.Dependencies{Resolver: s, Owners: s, Consent: consents, NewID: func() (string, error) { return "approval", nil }})
	cmd := start.StartCommand{Scope: client.AccountScope{SessionID: "session"}, Observation: approval.AccountObservation{PrincipalKey: "principal"}, Clock: s, Admission: s}
	out, err := service.Start(context.Background(), cmd)
	var failure *start.Failure
	if out != nil || err != start.ErrUnanswered || errors.As(err, &failure) || strings.Join(s.trace, " ") != "resolve open approve" {
		t.Fatal(out, err, s.trace)
	}
	// The capture is asked under the approval just minted and the facts it was
	// minted on.
	asked := consents.asked
	if asked.Account == nil || asked.Account.ApprovalID != "approval" || asked.Account.Grant != client.AccountGrant(s) || asked.Capture.Selection.ModelID != "model" || asked.Scope != cmd.Scope || asked.Observation != cmd.Observation || asked.Clock != cmd.Clock {
		t.Fatal("capture left the approved admission", asked)
	}
}

func TestStartWithoutConsentFailsAtTheCapture(t *testing.T) {
	s := &steps{}
	service := start.New(start.Dependencies{Resolver: s, Owners: s, NewID: func() (string, error) { return "approval", nil }})
	out, err := service.Start(context.Background(), start.StartCommand{Clock: s, Admission: s})
	var failure *start.Failure
	if out != nil || !errors.As(err, &failure) || failure.Stage != start.Capturing || err.Error() != "chat_model_capture_invalid" || strings.Join(s.trace, " ") != "resolve open approve" {
		t.Fatal(out, err, s.trace)
	}
}
