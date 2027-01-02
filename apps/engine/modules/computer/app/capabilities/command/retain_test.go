package command

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/tests/support/commandfixture"
)

func capturedFixture(t *testing.T) (*harness, *Attempt, *commandfixture.Publisher) {
	t.Helper()
	h := newHarness(t)
	f := commandfixture.NewOwned(t, []byte("out"), nil, true)
	commandfixture.Complete(t, f)
	p := staged{
		Origin:         commandfixture.Scope(),
		Service:        f.S,
		CollectionDone: make(chan struct{}),
	}.Attempt()
	h.stage("operation", p, false)
	publisher := &commandfixture.Publisher{
		Digest: strings.Repeat("c", 64),
		L:      &h.l.Held,
	}
	h.journal = publisher
	h.c = h.call()
	return h, p, publisher
}

func TestRetainPublishesOnceOutsideTheGate(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	err := p.retain(context.Background(), h.c, "operation")
	if err != nil || publisher.Publishes != 1 || publisher.UnderGate {
		t.Fatal("publication", err, publisher)
	}
	if kept := h.inspect(p); kept.Publication != publisher.Digest || kept.Result == nil || kept.Capturing {
		t.Fatal("acknowledged publication was not retained")
	}
	if err := p.retain(context.Background(), h.c, "operation"); commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_ATTEMPT_CONSUMED" || publisher.Publishes != 1 {
		t.Fatal("a second publication was attempted")
	}
}

func TestRetainLostAcknowledgementStaysUnknown(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	publisher.Err = errors.New("ack lost")
	err := p.retain(context.Background(), h.c, "operation")
	if f := commandfixture.FailureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown || h.l.Records["operation"].Failure == nil || p.execution.Publication != "" || !p.Process().Unknown {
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
	if err := (staged{}).Attempt().retain(context.Background(), h.c, "operation"); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("replaced attempt")
	}
	h.l.State.Frozen = true
	if err := p.retain(context.Background(), h.c, "operation"); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || publisher.Publishes != 0 {
		t.Fatal("frozen ledger")
	}
}

func TestMalformedPublicationKeepsOutputWithoutRepublishing(t *testing.T) {
	h, p, publisher := capturedFixture(t)
	publisher.Digest = strings.Repeat("A", 64)
	commandfixture.Unknown(t, p.retain(t.Context(), h.c, "operation"))
	kept := h.inspect(p)
	if kept.Result == nil || string(kept.Result.Observation.Stdout) != "out" || kept.Publication != "" || !p.Process().Unknown {
		t.Fatal("unacknowledged capture was lost or settled")
	}
	if err := p.retain(t.Context(), h.c, "operation"); commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_ATTEMPT_CONSUMED" || publisher.Publishes != 1 {
		t.Fatal("unacknowledged output was published again")
	}
}
