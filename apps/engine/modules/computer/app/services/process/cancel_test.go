package process

import (
	"context"
	"errors"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func cancelFixture(t *testing.T) (*connectorHarness, *Attempt, CancelCommand) {
	t.Helper()
	h := newConnectorHarness(t)
	f := newOwnedFixture(t, nil, nil, true)
	done := make(chan struct{})
	p := Fixture{Owner: h.slot, Origin: connectorScopeDouble(), Service: f.s, CollectionDone: done}.Attempt()
	h.stage("operation", p, true)
	return h, p, CancelCommand{CancelOperationID: "cancel", OperationID: "operation", Handle: "owned-child"}
}

func TestCancelControlsOnlyTheOriginalSlot(t *testing.T) {
	h, p, cmd := cancelFixture(t)
	other := *h.slot
	other.id = 2
	// The host reopened as it was: only the slot itself tells them apart.
	if other.Host() != h.slot.Host() {
		t.Fatal("the replacement is not of the same host")
	}
	if _, err := For(h.c, &other, nil).Cancel(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_CONTROL_LIFETIME_MISMATCH" || len(h.l.claims) != 0 {
		t.Fatal("a replacement slot adopted the control handle")
	}
	out, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd)
	if err != nil || out.Response.Status != processdomain.CancelStatusRequested || len(h.l.claims) != 1 || p.cancelling || p.cancelUnknown || !h.l.records["operation"].settled {
		t.Fatal("current cancel", out, err)
	}
}

func TestCancelRefusalsConsumeNoControl(t *testing.T) {
	h, p, cmd := cancelFixture(t)
	h.l.claim = errors.New("claimed")
	if _, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd); err == nil || p.cancelling || p.cancelUnknown || !h.l.records["operation"].settled {
		t.Fatal("refused claim consumed control", err)
	}
	stale := true
	h.slot.stale = &stale
	Edit(p, func(f *Fixture) { f.Owner = h.slot })
	if _, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || p.cancelling {
		t.Fatal("withdrawn slot reached the child")
	}
	cmd.CancelOperationID = cmd.OperationID
	if _, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cancel reused the original ID")
	}
}

func TestCancelRefusesAnAcknowledgedExit(t *testing.T) {
	h, p, cmd := cancelFixture(t)
	result := TerminalResult{Scope: connectorScopeDouble(), Intent: processdomain.Intent{OperationID: "operation"}}
	Edit(p, func(f *Fixture) { f.Result, f.Publication = &result, "digest" })
	if f := failureOf(t, func() error { _, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(h.l.claims) != 0 {
		t.Fatal("an invalid retained result was controlled", f)
	}
	Edit(p, func(f *Fixture) { f.Publication, f.PublishAttempted = "", true })
	if f := failureOf(t, func() error { _, err := For(h.c, h.slot, nil).Cancel(context.Background(), cmd); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("lost publication was controlled", f)
	}
}

func TestFullCancelLosesSlotBeforeStop(t *testing.T) {
	h, p, pipe := liveFull(t)
	stale := false
	h.slot.stale = &stale
	h.d.Claim = func(string) error { stale = true; return nil }
	on := For(NewConnector(h.d), h.slot, nil)
	_, err := on.Cancel(t.Context(), CancelCommand{OperationID: "operation", CancelOperationID: "stop", Handle: p.handle})
	if err == nil || pipe.cancels != 0 || p.cancelling || p.cancelUnknown {
		t.Fatal("withdrawn slot reached stop", err, pipe.cancels)
	}
}
