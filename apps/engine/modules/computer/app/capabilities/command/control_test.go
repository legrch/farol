package command

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// cancelFixture is a settled command of the harness's slot with its child.
func cancelFixture(t *testing.T) (*harness, *Attempt) {
	t.Helper()
	h := newHarness(t)
	f := commandfixture.NewOwned(t, nil, nil, true)
	p := staged{
		Owner:          h.slot,
		Origin:         commandfixture.Scope(),
		Service:        f.S,
		CollectionDone: make(chan struct{}),
	}.Attempt()
	h.stage("operation", p, true)
	return h, p
}

func TestControlClaimsOneCancellationUntilItEnds(t *testing.T) {
	h, p := cancelFixture(t)
	h.l.State.Reserved = identity.ClaudeLocal
	control, err := h.capability().Control(capabilityport.ControlParams{
		Operation: "operation",
		Handle:    "owned-child",
		Slot:      h.slot,
	})
	if err != nil || control.Exited() || control.Full() || !p.cancelling || h.l.Records["operation"].Settled {
		t.Fatal("not claimed", err)
	}
	_, err = h.capability().Control(capabilityport.ControlParams{
		Operation: "operation",
		Handle:    "owned-child",
		Slot:      h.slot,
	})
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("claimed twice", err)
	}
	control.End(false)
	if p.cancelling || p.cancelUnknown || !h.l.Records["operation"].Settled {
		t.Fatal("the claim was not released")
	}
	select {
	case <-p.cancelDone:
	default:
		t.Fatal("a waiter of the released claim was not woken")
	}
	if control, err = h.capability().Control(capabilityport.ControlParams{
		Operation: "operation",
		Handle:    "owned-child",
		Slot:      h.slot,
	}); err != nil {
		t.Fatal(err)
	}
	control.End(true)
	if !p.cancelUnknown || h.l.Records["operation"].Settled {
		t.Fatal("an unknown cancel was settled")
	}
}

// A ledger reserved for recovery admits no cancellation, and none is claimed.
func TestControlClaimsNothingOnAReservedLedger(t *testing.T) {
	h, p := cancelFixture(t)
	h.l.State.Reserved = identity.ChatGPT
	control, err := h.capability().Control(capabilityport.ControlParams{
		Operation: "operation",
		Handle:    "owned-child",
		Slot:      h.slot,
	})
	if control != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancelling || p.cancelDone != nil {
		t.Fatal("a reserved ledger claimed a cancel", err)
	}
}

func TestCancelRefusesAnAcknowledgedExit(t *testing.T) {
	h, p := cancelFixture(t)
	refused := func() *domain.ProcessFailure {
		_, err := h.capability().Control(capabilityport.ControlParams{
			Operation: "operation",
			Handle:    "owned-child",
			Slot:      h.slot,
		})
		return commandfixture.FailureOf(t, err)
	}
	result := process.Completion{
		Scope:  commandfixture.Scope(),
		Intent: process.Intent{OperationID: "operation"},
	}
	editAttempt(p, func(f *staged) { f.Result, f.Publication = &result, "digest" })
	if f := refused(); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(h.l.Claims) != 0 {
		t.Fatal("an invalid retained result was controlled", f)
	}
	editAttempt(p, func(f *staged) { f.Publication, f.PublishAttempted = "", true })
	if f := refused(); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("lost publication was controlled", f)
	}
	// An unknown cancel is answered before the published exit: without the
	// flag this released result would say that the child already exited.
	result.Observation.Handle, p.released = "owned-child", &released{}
	editAttempt(p, func(f *staged) { f.Publication, f.CancelUnknown = "digest", true })
	if f := refused(); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(h.l.Claims) != 0 || !p.cancelUnknown {
		t.Fatal("an unknown cancel was settled by a published exit", f)
	}
	// With the flag gone the released result is the child's exit: nothing is
	// claimed.
	editAttempt(p, func(f *staged) { f.CancelUnknown = false })
	control, err := h.capability().Control(capabilityport.ControlParams{
		Operation: "operation",
		Handle:    "owned-child",
		Slot:      h.slot,
	})
	if err != nil || !control.Exited() || p.cancelling {
		t.Fatal("an exited child was claimed", err)
	}
}

func TestFullCommandsStayWithTheStartingClient(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		h := newHarness(t)
		origin := commandfixture.Scope()
		origin.Host.Client = owner
		origin.ConnectionID = origin.Host.ConnectionID()
		other := origin.Host
		other.Client = identity.ChatGPT
		if owner == identity.ChatGPT {
			other.Client = identity.ClaudeLocal
		}
		foreign := &commandfixture.Slot{
			Served:     other,
			Connection: other.ConnectionID(),
		}
		p := staged{
			Origin:         origin,
			Service:        h.owned.S,
			CollectionDone: make(chan struct{}),
		}.Attempt()
		p.full, p.inputOpen, p.handle = true, true, "child"
		h.stage("operation", p, false)
		c := h.capability()
		if got, err := c.FindCommand(capabilityport.FindCommandParams{
			Operation: "operation",
			Reader: reader{
				Execution:  h.slot.Lease,
				caller:     owner,
				connection: origin.ConnectionID,
			},
		}); err != nil || got.Process != p.service {
			t.Fatal("owner lost its command", got, err)
		}
		if len(c.Jobs(origin.ConnectionID)) != 1 || len(c.Jobs(foreign.ConnectionID())) != 0 {
			t.Fatal("job crossed clients")
		}
		if got, err := c.Write(capabilityport.CommandWrite{
			OperationID:  "operation",
			Handle:       "child",
			ConnectionID: foreign.ConnectionID(),
		}); got != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
			t.Fatal("foreign input", got, err)
		}
		if got, err := c.Control(capabilityport.ControlParams{
			Operation: "operation",
			Handle:    "child",
			Slot:      foreign,
		}); got != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
			t.Fatal("foreign cancellation", got, err)
		}
		asked := reader{
			Execution:  h.slot.Lease,
			caller:     other.Client,
			connection: foreign.ConnectionID(),
		}
		for _, state := range []string{"running", "unknown", "released"} {
			switch state {
			case "unknown":
				p.cancelUnknown = true
			case "released":
				p.cancelUnknown = false
				p.execution.Result = &process.Completion{Scope: origin}
				p.released = &released{}
				p.service = nil
			}
			if got, err := c.FindCommand(capabilityport.FindCommandParams{
				Operation: "operation",
				Reader:    asked,
			}); got != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
				t.Fatal(state, got, err)
			}
		}
		repeat := attempted(h, "operation")
		repeat.Owner = foreign
		if got, err := c.Begin(t.Context(), repeat); got != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" {
			t.Fatal("operation ID reused", got, err)
		}
	}
}
