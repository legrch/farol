package process

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestPreparationKeepsOnlyClosedFactsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		code    string
		unknown bool
	}{
		"wrapped-policy": {fmt.Errorf("token /private: %w", &Failure{Code: "PROCESS_PREPARATION_POLICY_MISMATCH"}), "PROCESS_PREPARATION_POLICY_MISMATCH", false},
		"deadline":       {fmt.Errorf("x: %w", context.DeadlineExceeded), "PROCESS_PREPARATION_DEADLINE", false},
		"cancelled":      {context.Canceled, "PROCESS_CANCELLED", false},
		"authority":      {authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "/private"), "AUTHORITY_COMPUTER_MISMATCH", false},
		"native-unknown": {&NativeFailure{Unknown: true, FilesystemUnsupported: true}, "PROCESS_OUTCOME_UNKNOWN", true},
		"native-fs":      {&NativeFailure{FilesystemUnsupported: true}, "PROCESS_FILESYSTEM_UNSUPPORTED", false},
		"raw":            {errors.New("command=private"), "PROCESS_PREPARATION_UNAVAILABLE", false},
		"secret-code":    {&Failure{Code: "SECRET_TOKEN"}, "PROCESS_PREPARATION_UNAVAILABLE", false},
		"secret-unknown": {&Failure{Code: "SECRET_TOKEN", Unknown: true}, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		once := Preparation(tc.err)
		f := failureOf(t, once)
		if f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
		if twice := failureOf(t, Preparation(once)); *twice != *f {
			t.Fatal(name, "classifying twice changed the failure")
		}
	}
	reason := failureOf(t, Preparation(&Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "cwd_fence"}))
	if reason.NativeRefusalReason != "cwd_fence" {
		t.Fatal("native refusal reason lost")
	}
}

func selection(prepared Prepared, workspace ObservationWorkspace, err error) Selection {
	return func(context.Context, Execution) (Prepared, ObservationWorkspace, error) {
		return prepared, workspace, err
	}
}

func TestStartAdmitsOnceAndFinishesBeforeStartFailures(t *testing.T) {
	ctx := context.Background()
	h := newConnectorHarness(t)
	cmd := StartCommand{Slot: h.slot, OperationID: "operation", CallID: "call", Select: selection(nil, nil, &Failure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"})}
	if _, err := h.c.Start(ctx, cmd); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("start without reservations")
	}
	h.d.Reservations = reservationsDouble{h.owned.r}
	c := NewConnector(h.d)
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

type reservationsDouble struct{ r Reservation }

func (d reservationsDouble) ConnectorProcessReservation(ConnectorReservationScope) (Reservation, error) {
	return d.r, nil
}

func TestStartAdmissionOrder(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit    func(*connectorHarness, *StartCommand)
		code    string
		claimed bool
	}{
		"staging-scratch": {func(h *connectorHarness, _ *StartCommand) { h.l.scratch = true }, "PROCESS_UNAVAILABLE", false},
		"foreign-run": {func(_ *connectorHarness, c *StartCommand) {
			c.Run = &Run{Owns: func() bool { return false }}
		}, "PROCESS_UNAVAILABLE", false},
		"frozen":   {func(h *connectorHarness, _ *StartCommand) { h.l.state.Frozen = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"draining": {func(h *connectorHarness, _ *StartCommand) { h.l.state.Draining = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"claim":    {func(h *connectorHarness, _ *StartCommand) { h.l.claim = errors.New("claimed") }, "", true},
		"crossed": {func(h *connectorHarness, _ *StartCommand) {
			h.slot.admitFn = func() error { return authority.Fail("AUTHORITY_EXPIRED", "task-grant") }
		}, "", true},
	} {
		h := newConnectorHarness(t)
		h.d.Reservations = reservationsDouble{h.owned.r}
		cmd := StartCommand{OperationID: "operation", CallID: "call", Select: selection(nil, nil, nil)}
		tc.edit(h, &cmd)
		cmd.Slot = h.slot
		_, err := NewConnector(h.d).Start(ctx, cmd)
		if tc.code != "" && failureOf(t, err).Code != tc.code || err == nil || (len(h.l.claims) == 1) != tc.claimed {
			t.Fatal(name, err, h.l.claims)
		}
	}
}

func TestStartRefusesWhenTheLedgerFreezesDuringSelection(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Reservations = reservationsDouble{h.owned.r}
	frozen := func(context.Context, Execution) (Prepared, ObservationWorkspace, error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { held.State().Reserved = true })
		return h.owned.launch, workspaceFixture(h.owned.s, h.owned.lease.execution), nil
	}
	_, err := NewConnector(h.d).Start(context.Background(), StartCommand{Slot: h.slot, OperationID: "operation", CallID: "call", Select: frozen})
	if failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.l.records["operation"].attempt.service == nil || !h.l.records["operation"].settled {
		t.Fatal("start entered after a visible freeze", err)
	}
	if ledger.StartBlocked(h.l.state) != true {
		t.Fatal("reserved ledger does not block a start")
	}
}

func TestShellChecksItsInputBeforeTheSlot(t *testing.T) {
	h := newConnectorHarness(t)
	confirmed := 0
	cmd := ShellCommand{Slot: h.slot, OperationID: "operation", CallID: "call", Input: client.ShellInput{WorkspaceID: "code", RelativeCwd: "../x"},
		Select: func(context.Context, Execution, client.ShellInput) (Prepared, ObservationWorkspace, error) {
			return nil, nil, nil
		},
		Confirm: func(context.Context) error { confirmed++; return nil }}
	if _, err := h.c.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("escaping cwd")
	}
	cmd.Input.RelativeCwd, cmd.Run = ".", &Run{Workspace: "other"}
	if _, err := h.c.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("run outside its workspace")
	}
	cmd.Run, cmd.Confirm = nil, func(context.Context) error { return errors.New("crossed") }
	if _, err := h.c.Shell(context.Background(), cmd); err == nil || err.Error() != "crossed" {
		t.Fatal("slot confirmation error was not kept", err)
	}
}

func TestShellRefusesASealOutsideItsInput(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Reservations = reservationsDouble{h.owned.r}
	cmd := ShellCommand{Slot: h.slot, OperationID: "operation", CallID: "call", Input: client.ShellInput{WorkspaceID: "code", RelativeCwd: "sub"},
		Select: func(context.Context, Execution, client.ShellInput) (Prepared, ObservationWorkspace, error) {
			return h.owned.launch, workspaceFixture(h.owned.s, h.owned.lease.execution), nil
		},
		Confirm: func(context.Context) error { return nil }}
	if _, err := NewConnector(h.d).Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_PREPARATION_SCOPE_REFUSED" {
		t.Fatal("a seal outside the requested cwd was accepted", err)
	}
}
