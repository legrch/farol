package process

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func selection(prepared client.Prepared, workspace client.ObservationWorkspace, err error) Selection {
	return func(context.Context, capability.Execution) (client.Prepared, client.ObservationWorkspace, error) {
		return prepared, workspace, err
	}
}

func TestStartAdmitsOnceAndFinishesBeforeStartFailures(t *testing.T) {
	ctx := context.Background()
	h := newConnectorHarness(t)
	cmd := StartCommand{OperationID: "operation", CallID: "call"}
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	c := For(NewConnector(h.d), h.slot, nil).ForStart(selection(nil, nil, &processdomain.Failure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"}))
	if _, err := c.Start(ctx, cmd); failureOf(t, err).Code != "PROCESS_PREPARATION_WORKSPACE_STALE" {
		t.Fatal("refused preparation lost its code")
	}
	r := h.l.records["operation"]
	select {
	case <-r.attempt.collectionDone:
	default:
		t.Fatal("before-start failure left a collector")
	}
	if r.pending || !r.settled || r.failure == nil || len(h.l.claims) != 1 {
		t.Fatal("before-start failure was not settled once", r)
	}
	if _, err := c.Start(ctx, cmd); failureOf(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" || len(h.l.claims) != 1 {
		t.Fatal("a consumed operation ID was admitted again")
	}
}

func TestStartAdmissionOrder(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit    func(*connectorHarness)
		code    string
		claimed bool
	}{
		"frozen":         {func(h *connectorHarness) { h.l.state.Frozen = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"draining":       {func(h *connectorHarness) { h.l.state.Draining = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"claim":          {func(h *connectorHarness) { h.l.claim = errors.New("claimed") }, "", true},
		"no-reservation": {func(h *connectorHarness) { h.d.Journal = &journalDouble{} }, "PROCESS_UNAVAILABLE", true},
		"crossed": {func(h *connectorHarness) {
			h.slot.admitFn = func() error { return authority.Fail("AUTHORITY_EXPIRED", "task-grant") }
		}, "", true},
	} {
		h := newConnectorHarness(t)
		h.d.Journal = &journalDouble{reservation: h.owned.r}
		cmd := StartCommand{OperationID: "operation", CallID: "call"}
		if tc.edit != nil {
			tc.edit(h)
		}
		_, err := For(NewConnector(h.d), h.slot, nil).ForStart(selection(nil, nil, nil)).Start(ctx, cmd)
		if tc.code != "" && failureOf(t, err).Code != tc.code || err == nil || (len(h.l.claims) == 1) != tc.claimed {
			t.Fatal(name, err, h.l.claims)
		}
	}
}

func TestStartRefusesWhenTheLedgerFreezesDuringSelection(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	frozen := func(context.Context, capability.Execution) (client.Prepared, client.ObservationWorkspace, error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { held.State().Reserved = true })
		return h.owned.launch, workspaceFixture(h.owned.launch.seal, h.owned.lease.execution), nil
	}
	_, err := For(NewConnector(h.d), h.slot, nil).ForStart(frozen).Start(context.Background(), StartCommand{OperationID: "operation", CallID: "call"})
	if failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.l.records["operation"].attempt.service == nil || !h.l.records["operation"].settled {
		t.Fatal("start entered after a visible freeze", err)
	}
	if ledger.StartBlocked(h.l.state) != true {
		t.Fatal("reserved ledger does not block a start")
	}
}

func TestFullStartChecksParticipantCapacityBeforeClaims(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.commands = authority.FullCommands
	for i := range ledger.MaximumCommandsPerParticipant {
		h.l.records[fmt.Sprint(i)] = &recordDouble{pending: true, attempt: &Attempt{participant: "participant", full: true}}
	}
	on := For(h.c, h.slot, nil).ForStart(selection(nil, nil, nil))
	cmd := StartCommand{OperationID: "next", CallID: "call"}
	if _, err := on.Start(t.Context(), cmd); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || len(h.l.claims) != 0 {
		t.Fatal("over capacity start claimed", err)
	}
	cmd.OperationID = "0"
	if _, err := on.Start(t.Context(), cmd); !failureOf(t, err).Unknown {
		t.Fatal("capacity hid a consumed operation", err)
	}
	h.l.records["0"].attempt.participant = "another"
	cmd.OperationID = "next"
	if _, err := on.Start(t.Context(), cmd); err == nil || len(h.l.claims) != 1 || h.l.records["next"].attempt.Process().ParticipantID != "participant" {
		t.Fatal("another participant used a slot or the absent reservation passed", err)
	}
}

func TestQuitCancelsPendingPreparationsAndBoundsConcurrentStarts(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.commands = authority.FullCommands
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	c := NewConnector(h.d)
	on := For(c, h.slot, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered := make(chan struct{})
	done := make(chan error, ledger.MaximumCommandsPerParticipant)
	prepare := func(ctx context.Context, _ capability.Execution) (client.Prepared, client.ObservationWorkspace, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	for i := range ledger.MaximumCommandsPerParticipant {
		go func() {
			_, err := on.ForStart(prepare).Start(ctx, StartCommand{OperationID: fmt.Sprint(i), CallID: "call"})
			done <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("preparation never began")
		}
	}
	if _, err := on.ForStart(selection(nil, nil, nil)).Start(ctx, StartCommand{OperationID: "extra", CallID: "call"}); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || len(h.l.claims) != ledger.MaximumCommandsPerParticipant {
		t.Fatal("extra start admitted", err)
	}
	if _, err := c.Drain(ctx, DrainCommand{}); err != nil || ctx.Err() != nil {
		t.Fatal("drain failed to interrupt preparation", err)
	}
	for range ledger.MaximumCommandsPerParticipant {
		if err := <-done; failureOf(t, err).Code != "PROCESS_CANCELLED" {
			t.Fatal("preparation was not cancelled", err)
		}
	}
	if h.owned.r.calls != 0 || h.owned.launch.calls != 0 {
		t.Fatal("quit reached dispatch")
	}
}

func TestWorkspaceStartIgnoresParticipantFullLimit(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.commands = authority.WorkspaceCommands
	for i := range ledger.MaximumCommandsPerParticipant {
		h.l.records[fmt.Sprint(i)] = &recordDouble{pending: true, attempt: &Attempt{participant: "participant"}}
	}
	_, err := For(h.c, h.slot, nil).ForStart(selection(nil, nil, nil)).Start(t.Context(), StartCommand{OperationID: "next", CallID: "call"})
	if len(h.l.claims) != 1 {
		t.Fatal("workspace start blocked before claim", err)
	}
}
