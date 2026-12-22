package process

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type publisherDouble struct {
	digest    string
	err       error
	publishes int
	underGate bool
	l         *ledgerDouble
}

func (p *publisherDouble) PublishProcessTerminal(context.Context, TerminalResult) (string, error) {
	p.publishes++
	p.underGate = p.underGate || p.l.held
	return p.digest, p.err
}

func capturedFixture(t *testing.T) (*connectorHarness, *Attempt, *publisherDouble, func(context.Context) (*TerminalResult, error)) {
	t.Helper()
	h := newConnectorHarness(t)
	f := newOwnedFixture(t, []byte("out"), nil, true)
	completeOwned(t, f)
	result, err := f.s.capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := Fixture{Origin: result.Scope, Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
	h.stage("operation", p, false)
	publisher := &publisherDouble{digest: strings.Repeat("c", 64), l: h.l}
	h.d.Publisher = publisher
	h.c = NewConnector(h.d)
	return h, p, publisher, func(context.Context) (*TerminalResult, error) { copy := result.Clone(); return &copy, nil }
}

func TestRetainPublishesOnceOutsideTheGate(t *testing.T) {
	h, p, publisher, capture := capturedFixture(t)
	out, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture})
	if err != nil || out.Digest != publisher.digest || publisher.publishes != 1 || publisher.underGate {
		t.Fatal("publication", out, err, publisher)
	}
	if p.publication != publisher.digest || p.result == nil || p.capturing {
		t.Fatal("acknowledged publication was not retained")
	}
	if _, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture}); failureOf(t, err).Code != "PROCESS_RESULT_ATTEMPT_CONSUMED" || publisher.publishes != 1 {
		t.Fatal("a second publication was attempted")
	}
}

func TestRetainLostAcknowledgementStaysUnknown(t *testing.T) {
	h, p, publisher, capture := capturedFixture(t)
	publisher.err = errors.New("ack lost")
	_, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture})
	if f := failureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown || h.l.records["operation"].failure == nil || p.publication != "" || !p.Process().Unknown {
		t.Fatal("lost ACK was settled", err)
	}
	select {
	case <-p.publicationDone:
	default:
		t.Fatal("publication witness left open")
	}
}

func TestRetainRefusesAReplacedOrUnreadyAttempt(t *testing.T) {
	h, p, publisher, capture := capturedFixture(t)
	if _, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: Fixture{}.Attempt(), Capture: capture}); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("replaced attempt")
	}
	h.l.state.Frozen = true
	if _, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture}); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || publisher.publishes != 0 {
		t.Fatal("frozen ledger")
	}
	h.d.Publisher = nil
	if _, err := NewConnector(h.d).Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture}); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("no publisher")
	}
}

func TestCapturePortReturnsTheOwnedResultOrNone(t *testing.T) {
	f := newOwnedFixture(t, []byte("port bytes"), nil, true)
	if out, err := f.s.capture(context.Background()); out != nil || err == nil || err.Error() != "PROCESS_COMPLETION_UNAVAILABLE" {
		t.Fatal("refusal returned a result", out, err)
	}
	completeOwned(t, f)
	owned, err := f.s.CaptureOwnedTerminal(context.Background(), CaptureOwnedTerminalCommand{})
	if err != nil || owned == nil {
		t.Fatal(err)
	}
	out, err := f.s.capture(context.Background())
	if err != nil || out == nil || string(out.Observation.Stdout) != "port bytes" || !reflect.DeepEqual(*out, owned.Terminal) {
		t.Fatal("port lost the owned result", out, err)
	}
}
