package process

import (
	"context"
	"errors"
	"strings"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type publisherDouble struct {
	journalDouble
	digest    string
	err       error
	publishes int
	underGate bool
	l         *ledgerDouble
}

func (p *publisherDouble) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	p.publishes++
	p.underGate = p.underGate || p.l.held.Load()
	return p.digest, p.err
}

func capturedFixture(t *testing.T) (*connectorHarness, *Attempt, *publisherDouble) {
	t.Helper()
	h := newConnectorHarness(t)
	f := newOwnedFixture(t, []byte("out"), nil, true)
	completeOwned(t, f)
	p := staged{Origin: connectorScopeDouble(), Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
	h.stage("operation", p, false)
	publisher := &publisherDouble{digest: strings.Repeat("c", 64), l: h.l}
	h.d.Journal = publisher
	h.c = NewConnector(h.d)
	return h, p, publisher
}

func TestRetainPublishesOnceOutsideTheGate(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	err := p.retain(context.Background(), h.c, "operation")
	if err != nil || publisher.publishes != 1 || publisher.underGate {
		t.Fatal("publication", err, publisher)
	}
	if kept := h.inspect(p); kept.Publication != publisher.digest || kept.Result == nil || kept.Capturing {
		t.Fatal("acknowledged publication was not retained")
	}
	if err := p.retain(context.Background(), h.c, "operation"); failureOf(t, err).Code != "PROCESS_RESULT_ATTEMPT_CONSUMED" || publisher.publishes != 1 {
		t.Fatal("a second publication was attempted")
	}
}

func TestRetainLostAcknowledgementStaysUnknown(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	publisher.err = errors.New("ack lost")
	err := p.retain(context.Background(), h.c, "operation")
	if f := failureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown || h.l.records["operation"].failure == nil || p.execution.Publication != "" || !p.Process().Unknown {
		t.Fatal("lost ACK was settled", err)
	}
	select {
	case <-p.publicationDone:
	default:
		t.Fatal("publication witness left open")
	}
}

func TestRetainRefusesAReplacedOrUnreadyAttempt(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	if err := (staged{}).Attempt().retain(context.Background(), h.c, "operation"); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("replaced attempt")
	}
	h.l.state.Frozen = true
	if err := p.retain(context.Background(), h.c, "operation"); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || publisher.publishes != 0 {
		t.Fatal("frozen ledger")
	}
}

func TestMalformedPublicationKeepsOutputWithoutRepublishing(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	publisher.digest = strings.Repeat("A", 64)
	unknown(t, p.retain(t.Context(), h.c, "operation"))
	kept := h.inspect(p)
	if kept.Result == nil || string(kept.Result.Observation.Stdout) != "out" || kept.Publication != "" || !p.Process().Unknown {
		t.Fatal("unacknowledged capture was lost or settled")
	}
	if err := p.retain(t.Context(), h.c, "operation"); failureOf(t, err).Code != "PROCESS_RESULT_ATTEMPT_CONSUMED" || publisher.publishes != 1 {
		t.Fatal("unacknowledged output was published again")
	}
}
