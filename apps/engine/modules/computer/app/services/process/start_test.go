package process

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func selection(prepared client.Prepared, workspace client.ObservationWorkspace, err error) capability.ShellSelection {
	return func(context.Context, capability.Execution, processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return prepared, workspace, err
	}
}

// named is the command of one operation in the slot's mode, over the input the
// fixture's seal answers.
func named(h *connectorHarness, operation string) StartCommand {
	return StartCommand{OperationID: operation, CallID: "call", Full: h.slot.commands == authority.FullCommands,
		Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "."}}
}

// confirmed is an execution nothing has crossed.
func confirmed(context.Context) error { return nil }

func TestStartAdmitsOnceAndFinishesBeforeStartFailures(t *testing.T) {
	ctx := context.Background()
	h := newConnectorHarness(t)
	cmd := named(h, "operation")
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	c := For(New(h.d), h.slot, selection(nil, nil, &processdomain.Failure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"})).ForStart(confirmed)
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
		cmd := named(h, "operation")
		if tc.edit != nil {
			tc.edit(h)
		}
		_, err := For(New(h.d), h.slot, selection(nil, nil, nil)).ForStart(confirmed).Start(ctx, cmd)
		if tc.code != "" && failureOf(t, err).Code != tc.code || err == nil || (len(h.l.claims) == 1) != tc.claimed {
			t.Fatal(name, err, h.l.claims)
		}
	}
}

func TestStartRefusesWhenTheLedgerFreezesDuringSelection(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	frozen := func(context.Context, capability.Execution, processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { held.State().Reserved = true })
		return h.owned.launch, workspaceFixture(h.owned.launch.seal, h.owned.lease.execution), nil
	}
	_, err := For(New(h.d), h.slot, frozen).ForStart(confirmed).Start(context.Background(), named(h, "operation"))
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
	on := For(h.c, h.slot, selection(nil, nil, nil)).ForStart(confirmed)
	cmd := named(h, "next")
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
	c := New(h.d)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered := make(chan struct{})
	done := make(chan error, ledger.MaximumCommandsPerParticipant)
	prepare := func(ctx context.Context, _ capability.Execution, _ processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	for i := range ledger.MaximumCommandsPerParticipant {
		go func() {
			_, err := For(c, h.slot, prepare).ForStart(confirmed).Start(ctx, named(h, fmt.Sprint(i)))
			done <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("preparation never began")
		}
	}
	if _, err := For(c, h.slot, selection(nil, nil, nil)).ForStart(confirmed).Start(ctx, named(h, "extra")); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" || len(h.l.claims) != ledger.MaximumCommandsPerParticipant {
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
	_, err := For(h.c, h.slot, selection(nil, nil, nil)).ForStart(confirmed).Start(t.Context(), named(h, "next"))
	if len(h.l.claims) != 1 {
		t.Fatal("workspace start blocked before claim", err)
	}
}

func TestShellChecksItsInputBeforeTheSlot(t *testing.T) {
	h := newConnectorHarness(t)
	confirmed := 0
	cmd := StartCommand{OperationID: "operation", CallID: "call", Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "../x"}}
	on := For(h.c, h.slot, func(context.Context, capability.Execution, processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	})
	confirm := func(context.Context) error { confirmed++; return nil }
	shell := on.ForStart(confirm)
	if _, err := shell.Start(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("escaping cwd")
	}
	cmd.Input.RelativeCwd = "."
	shell = on.ForStart(func(context.Context) error { return errors.New("crossed") })
	if _, err := shell.Start(context.Background(), cmd); err == nil || err.Error() != "crossed" {
		t.Fatal("slot confirmation error was not kept", err)
	}
}

func TestShellRefusesASealOutsideItsInput(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	cmd := StartCommand{OperationID: "operation", CallID: "call", Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "sub"}}
	on := For(New(h.d), h.slot, func(context.Context, capability.Execution, processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return h.owned.launch, workspaceFixture(h.owned.launch.seal, h.owned.lease.execution), nil
	}).ForStart(func(context.Context) error { return nil })
	if _, err := on.Start(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_PREPARATION_SCOPE_REFUSED" {
		t.Fatal("a seal outside the requested cwd was accepted", err)
	}
}

func TestShellWithoutASelectionReachesNothing(t *testing.T) {
	h := newConnectorHarness(t)
	cmd := StartCommand{OperationID: "operation", CallID: "call", Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "."}}
	if _, err := For(h.c, h.slot, nil).ForStart(func(context.Context) error { t.Fatal("the slot was asked"); return nil }).Start(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || len(h.l.claims) != 0 {
		t.Fatal("a shell ran without a selection", err)
	}
}

func TestFullStartConsumesOneAttemptEvenWhenAnswerIsLost(t *testing.T) {
	for _, phase := range []string{"normal", "lost", "downgrade", "wrong-mode"} {
		t.Run(phase, func(t *testing.T) {
			h := newConnectorHarness(t)
			f := h.owned
			fullGrant(f.lease.execution)
			f.child.mutate = func(_ int, o *processdomain.Observation) {
				o.Supervisor, o.DescendantCleanup = processdomain.SupervisorExited, processdomain.CleanupUnverified
			}
			h.slot.commands, h.slot.lease = authority.FullCommands, f.lease
			publisher := &publisherDouble{journalDouble: journalDouble{reservation: f.r}, digest: strings.Repeat("c", 64), l: h.l}
			h.d.Journal = publisher
			if phase != "wrong-mode" {
				f.launch.seal = processdomain.Seal{Digest: f.launch.seal.Digest, Full: true, Write: true, Cwd: "/outside"}
			}
			if phase == "lost" {
				f.launch.after = func() { f.lease.closed = true }
			}
			if phase == "downgrade" {
				f.r.before = func() { f.lease.a.Commands = authority.WorkspaceCommands }
			}
			selected := 0
			on := For(New(h.d), h.slot, func(_ context.Context, l capability.Execution, in processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
				selected++
				if !in.Write || l != f.lease {
					t.Fatal("wrong write classification or lease")
				}
				return f.launch, nil, nil
			}).ForStart(func(context.Context) error { return nil })
			cmd := StartCommand{OperationID: "operation", CallID: "call", Input: processdomain.ShellInput{Command: "private", RelativeCwd: "/outside"}}
			if _, err := on.Start(t.Context(), cmd); failureOf(t, err).Code != "PROCESS_ACCESS_MISMATCH" || selected != 0 || len(h.l.claims) != 0 {
				t.Fatal("stale request reached admission")
			}
			cmd.Full = true
			out, err := on.Start(t.Context(), cmd)
			if phase == "normal" && (err != nil || out == nil) || phase != "normal" && (err == nil || out != nil) {
				t.Fatal("unexpected start", err)
			}
			if phase == "lost" {
				unknown(t, err)
			}
			if _, err = on.Start(t.Context(), cmd); err == nil || selected != 1 || len(h.l.claims) != 1 {
				t.Fatal("duplicate start")
			}
			p := h.l.records["operation"].attempt
			<-p.collectionDone
			if phase == "downgrade" || phase == "wrong-mode" {
				if f.launch.calls != 0 {
					t.Fatal("disallowed launch")
				}
				return
			}
			if f.launch.calls != 1 || f.r.calls != 1 || publisher.publishes != 1 || f.child.waits.Load() != 1 || p.auditCommand != (output.CommandExcerpt{}) {
				t.Fatal("lost ownership or exposed private command", p.collectionErr)
			}
		})
	}
}

func TestConcurrentShellKeepsOneSelectionAndOneChild(t *testing.T) {
	h := newConnectorHarness(t)
	f := h.owned
	h.slot.lease = f.lease
	publisher := &publisherDouble{journalDouble: journalDouble{reservation: f.r}, digest: strings.Repeat("c", 64), l: h.l}
	h.d.Journal = publisher
	entered, resume := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var selections atomic.Int32
	shell := For(New(h.d), h.slot, func(ctx context.Context, lease capability.Execution, _ processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		if selections.Add(1) != 1 || lease != f.lease {
			return nil, nil, errors.New("unexpected selection")
		}
		close(entered)
		select {
		case <-resume:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		return f.launch, workspaceFixture(f.launch.seal, f.lease.execution), nil
	}).ForStart(func(context.Context) error { return nil })
	cmd := StartCommand{OperationID: "operation", CallID: "call", Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "."}}
	done := make(chan error, 1)
	go func() {
		_, err := shell.Start(ctx, cmd)
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("start ended before selection", err)
	case <-ctx.Done():
		t.Fatal("selection did not begin")
	}
	out, err := shell.Start(ctx, cmd)
	close(resume)
	unknown(t, err)
	if err := <-done; err != nil || out != nil {
		t.Fatal("only the original start should succeed", err)
	}
	p := h.l.records["operation"].attempt
	select {
	case <-p.collectionDone:
	case <-ctx.Done():
		t.Fatal("collection did not finish")
	}
	kept := h.inspect(p)
	if selections.Load() != 1 || len(h.l.claims) != 1 || f.r.calls != 1 || f.launch.calls != 1 ||
		f.child.waits.Load() != 1 || publisher.publishes != 1 || kept.Publication != publisher.digest ||
		kept.Result == nil || kept.Result.Observation.Handle != f.child.Handle() {
		t.Fatal("concurrent start lost or duplicated the original child", kept.CollectionErr)
	}
}

func TestProjectWithoutAFilterIsUnavailable(t *testing.T) {
	h := newConnectorHarness(t)
	out := h.c.filter(context.Background(), "git status")
	if out != output.ProjectCommand("git status", nil) {
		t.Fatal("projection without a filter", out)
	}
}
