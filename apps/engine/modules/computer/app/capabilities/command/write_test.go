package command

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestWriteConsumesASequenceOnlyOfASentInput(t *testing.T) {
	h := newHarness(t)
	p := staged{
		Origin:         commandfixture.Scope(),
		Service:        h.owned.S,
		CollectionDone: make(chan struct{}),
	}.Attempt()
	p.full, p.inputOpen, p.handle = true, true, "owned-child"
	h.stage("operation", p, false)
	write := func(sequence uint32) (capabilityport.CommandInput, error) {
		return h.capability().Write(capabilityport.CommandWrite{
			OperationID:  "operation",
			Handle:       "owned-child",
			ConnectionID: "configured",
			Sequence:     sequence,
		})
	}
	refused := func(sequence uint32, unknown bool) {
		t.Helper()
		if _, err := write(sequence); commandfixture.FailureOf(t, err).Unknown != unknown {
			t.Fatal(sequence, err)
		}
	}
	for _, step := range []struct {
		sequence uint32
		sent     bool
		known    bool
		closed   bool
		next     uint32
		open     bool
		lost     bool
	}{
		{sequence: 0, next: 0, open: true},
		{sequence: 0, sent: true, known: true, next: 1, open: true},
		{sequence: 1, sent: true, next: 2, lost: true},
	} {
		input, err := write(step.sequence)
		if err != nil {
			t.Fatal(err)
		}
		refused(step.sequence, true) // One write at a time.
		input.End(capabilityport.CommandEndParams{
			Sent:   step.sent,
			Known:  step.known,
			Closed: step.closed,
		})
		if p.sequence != step.next || p.inputOpen != step.open || p.inputUnknown != step.lost || p.inputDone != nil {
			t.Fatal(step, p.sequence, p.inputOpen, p.inputUnknown)
		}
	}
	refused(2, true)
	p.inputUnknown, p.inputOpen = false, true
	input, err := write(2)
	if err != nil {
		t.Fatal(err)
	}
	input.End(capabilityport.CommandEndParams{
		Sent:   true,
		Known:  true,
		Closed: true,
	})
	if p.sequence != 3 || p.inputOpen {
		t.Fatal("the closed pipe stayed open")
	}
	refused(3, false)
}
