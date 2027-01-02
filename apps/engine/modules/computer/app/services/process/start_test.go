package process

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func selection(prepared clientport.Prepared, workspace clientport.ObservationWorkspace, err error) capabilityport.ShellSelector {
	return shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return prepared, workspace, err
	})
}

// named is the command of one operation in the slot's mode, over the input the
// fixture's seal answers.
func named(h *connectorHarness, operation string) StartProcessCommand {
	return StartProcessCommand{
		OperationID: operation,
		CallID:      "call",
		Full:        h.slot.Level == authority.FullCommands,
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: ".",
		},
	}
}

// confirmed is an execution nothing has crossed.
func confirmed(context.Context) error { return nil }

func TestStartAdmitsOnceAndFinishesBeforeStartFailures(t *testing.T) {
	ctx := context.Background()
	h := newConnectorHarness(t)
	cmd := named(h, "operation")
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	c := For(New(h.d), h.slot, selection(nil, nil, &domain.ProcessFailure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"})).ForStart(confirmed)
	if _, err := c.StartProcess(ctx, cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_PREPARATION_WORKSPACE_STALE" {
		t.Fatal("refused preparation lost its code")
	}
	r := h.l.Records["operation"]
	select {
	case <-r.Attempt.CollectionDone():
	default:
		t.Fatal("before-start failure left a collector")
	}
	if r.Pending || !r.Settled || r.Failure == nil || len(h.l.Claims) != 1 {
		t.Fatal("before-start failure was not settled once", r)
	}
	if _, err := c.StartProcess(ctx, cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" || len(h.l.Claims) != 1 {
		t.Fatal("a consumed operation ID was admitted again")
	}
}

// The slot names the client of a command, whatever its input says.
func TestStartTakesTheClientOfTheSlot(t *testing.T) {
	h := newConnectorHarness(t)
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	var asked identity.Client
	selected := shellDouble(func(_ context.Context, _ capabilityport.Execution, in process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		asked = in.Client
		return nil, nil, errors.New("enough")
	})
	cmd := named(h, "operation")
	cmd.Input.Client = identity.ClaudeLocal
	if _, err := For(New(h.d), h.slot, selected).ForStart(confirmed).StartProcess(t.Context(), cmd); err == nil || asked != identity.ChatGPT {
		t.Fatal(asked, err)
	}
}

func TestStartAdmissionOrder(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit    func(*connectorHarness)
		code    string
		claimed bool
	}{
		"frozen":         {func(h *connectorHarness) { h.l.State.Frozen = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"draining":       {func(h *connectorHarness) { h.l.State.Draining = true }, "PROCESS_OUTCOME_UNKNOWN", false},
		"claim":          {func(h *connectorHarness) { h.l.Claim = errors.New("claimed") }, "", true},
		"no-reservation": {func(h *connectorHarness) { h.journal = &commandfixture.Journal{} }, "PROCESS_UNAVAILABLE", true},
		"crossed": {func(h *connectorHarness) {
			h.slot.AdmitFn = func() error { return authority.Fail("AUTHORITY_EXPIRED", "task-grant") }
		}, "", true},
	} {
		h := newConnectorHarness(t)
		h.journal = &commandfixture.Journal{Reservation: h.owned.R}
		cmd := named(h, "operation")
		if tc.edit != nil {
			tc.edit(h)
		}
		_, err := For(New(h.d), h.slot, selection(nil, nil, nil)).ForStart(confirmed).StartProcess(ctx, cmd)
		if tc.code != "" && commandfixture.FailureOf(t, err).Code != tc.code || err == nil || (len(h.l.Claims) == 1) != tc.claimed {
			t.Fatal(name, err, h.l.Claims)
		}
	}
}

func TestStartRefusesWhenTheLedgerFreezesDuringSelection(t *testing.T) {
	h := newConnectorHarness(t)
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	frozen := shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		h.l.WithGate(func(held repoport.LedgerHeld[*commandcap.Attempt]) { held.State().Reserved = identity.ChatGPT })
		return h.owned.Launch, commandfixture.WorkspaceOf(h.owned.Launch.Seal(), h.owned.Lease.Execution), nil
	})
	_, err := For(New(h.d), h.slot, frozen).ForStart(confirmed).StartProcess(context.Background(), named(h, "operation"))
	if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || !h.l.Records["operation"].Attempt.Process().Service || !h.l.Records["operation"].Settled {
		t.Fatal("start entered after a visible freeze", err)
	}
	if ledger.StartBlocked(h.l.State, identity.ChatGPT) != true {
		t.Fatal("reserved ledger does not block a start")
	}
}

func TestFullStartChecksParticipantCapacityBeforeClaims(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.Level = authority.FullCommands
	for i := range ledger.MaximumCommandsPerParticipant {
		h.admit(t, fmt.Sprint(i), "participant", true)
	}
	on := For(h.c, h.slot, selection(nil, nil, nil)).ForStart(confirmed)
	cmd := named(h, "next")
	if _, err := on.StartProcess(t.Context(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || len(h.l.Claims) != 0 {
		t.Fatal("over capacity start claimed", err)
	}
	cmd.OperationID = "0"
	if _, err := on.StartProcess(t.Context(), cmd); !commandfixture.FailureOf(t, err).Unknown {
		t.Fatal("capacity hid a consumed operation", err)
	}
	delete(h.l.Records, "0")
	h.admit(t, "0", "another", true)
	cmd.OperationID = "next"
	if _, err := on.StartProcess(t.Context(), cmd); err == nil || len(h.l.Claims) != 1 || h.l.Records["next"].Attempt.Process().ParticipantID != "participant" {
		t.Fatal("another participant used a slot or the absent reservation passed", err)
	}
}

func TestQuitCancelsPendingPreparationsAndBoundsConcurrentStarts(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.Level = authority.FullCommands
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	c := New(h.d)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered := make(chan struct{})
	done := make(chan error, ledger.MaximumCommandsPerParticipant)
	prepare := shellDouble(func(ctx context.Context, _ capabilityport.Execution, _ process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, nil, ctx.Err()
	})
	for i := range ledger.MaximumCommandsPerParticipant {
		go func() {
			_, err := For(c, h.slot, prepare).ForStart(confirmed).StartProcess(ctx, named(h, fmt.Sprint(i)))
			done <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("preparation never began")
		}
	}
	if _, err := For(c, h.slot, selection(nil, nil, nil)).ForStart(confirmed).StartProcess(ctx, named(h, "extra")); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || len(h.l.Claims) != ledger.MaximumCommandsPerParticipant {
		t.Fatal("extra start admitted", err)
	}
	if err := h.commands.DrainProcesses(ctx); err != nil || ctx.Err() != nil {
		t.Fatal("drain failed to interrupt preparation", err)
	}
	for range ledger.MaximumCommandsPerParticipant {
		if err := <-done; commandfixture.FailureOf(t, err).Code != "PROCESS_CANCELLED" {
			t.Fatal("preparation was not cancelled", err)
		}
	}
	if h.owned.R.Calls != 0 || h.owned.Launch.Calls != 0 {
		t.Fatal("quit reached dispatch")
	}
}

func TestWorkspaceStartIgnoresParticipantFullLimit(t *testing.T) {
	h := newConnectorHarness(t)
	h.slot.Level = authority.WorkspaceCommands
	for i := range ledger.MaximumCommandsPerParticipant {
		h.admit(t, fmt.Sprint(i), "participant", false)
	}
	_, err := For(h.c, h.slot, selection(nil, nil, nil)).ForStart(confirmed).StartProcess(t.Context(), named(h, "next"))
	if len(h.l.Claims) != 1 {
		t.Fatal("workspace start blocked before claim", err)
	}
}

func TestShellChecksItsInputBeforeTheSlot(t *testing.T) {
	h := newConnectorHarness(t)
	confirmed := 0
	cmd := StartProcessCommand{
		OperationID: "operation",
		CallID:      "call",
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: "../x",
		},
	}
	on := For(h.c, h.slot, shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, nil
	}))
	confirm := func(context.Context) error { confirmed++; return nil }
	shell := on.ForStart(confirm)
	if _, err := shell.StartProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("escaping cwd")
	}
	cmd.Input.RelativeCwd = "."
	shell = on.ForStart(func(context.Context) error { return errors.New("crossed") })
	if _, err := shell.StartProcess(context.Background(), cmd); err == nil || err.Error() != "crossed" {
		t.Fatal("slot confirmation error was not kept", err)
	}
}

func TestShellRefusesASealOutsideItsInput(t *testing.T) {
	h := newConnectorHarness(t)
	h.journal = &commandfixture.Journal{Reservation: h.owned.R}
	cmd := StartProcessCommand{
		OperationID: "operation",
		CallID:      "call",
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: "sub",
		},
	}
	on := For(New(h.d), h.slot, shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return h.owned.Launch, commandfixture.WorkspaceOf(h.owned.Launch.Seal(), h.owned.Lease.Execution), nil
	})).ForStart(func(context.Context) error { return nil })
	if _, err := on.StartProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_PREPARATION_SCOPE_REFUSED" {
		t.Fatal("a seal outside the requested cwd was accepted", err)
	}
}

func TestShellWithoutASelectionReachesNothing(t *testing.T) {
	h := newConnectorHarness(t)
	cmd := StartProcessCommand{
		OperationID: "operation",
		CallID:      "call",
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: ".",
		},
	}
	if _, err := For(h.c, h.slot, nil).ForStart(func(context.Context) error { t.Fatal("the slot was asked"); return nil }).StartProcess(context.Background(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" || len(h.l.Claims) != 0 {
		t.Fatal("a shell ran without a selection", err)
	}
}

func TestFullStartConsumesOneAttemptEvenWhenAnswerIsLost(t *testing.T) {
	for _, phase := range []string{"normal", "lost", "downgrade", "wrong-mode"} {
		t.Run(phase, func(t *testing.T) {
			h := newConnectorHarness(t)
			f := h.owned
			commandfixture.FullGrant(f.Lease.Execution)
			f.Child.Mutate = func(_ int, o *process.Observation) {
				o.Supervisor, o.GroupCleanup = process.SupervisorExited, process.CleanupUnverified
			}
			h.slot.Level, h.slot.Lease = authority.FullCommands, f.Lease
			publisher := &commandfixture.Publisher{
				Journal: commandfixture.Journal{Reservation: f.R},
				Digest:  strings.Repeat("c", 64),
				L:       &h.l.Held,
			}
			h.journal = publisher
			if phase != "wrong-mode" {
				f.Launch.Sealed = process.Seal{
					Digest: f.Launch.Sealed.Digest,
					Full:   true,
					Write:  true,
					Cwd:    "/outside",
				}
			}
			if phase == "lost" {
				f.Launch.After = func() { f.Lease.Closed = true }
			}
			if phase == "downgrade" {
				f.R.Before = func() { f.Lease.A.Commands = authority.WorkspaceCommands }
			}
			selected := 0
			commands := &spied{Commands: h.commands}
			h.d.Filter = plainAudit{}
			h.d.Commands = commands
			on := For(New(h.d), h.slot, shellDouble(func(_ context.Context, l capabilityport.Execution, in process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
				selected++
				if !in.Write || l != f.Lease {
					t.Fatal("wrong write classification or lease")
				}
				return f.Launch, nil, nil
			})).ForStart(func(context.Context) error { return nil })
			cmd := StartProcessCommand{
				OperationID: "operation",
				CallID:      "call",
				Input: process.ShellInput{
					Command:     "private",
					RelativeCwd: "/outside",
				},
			}
			if _, err := on.StartProcess(t.Context(), cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_ACCESS_MISMATCH" || selected != 0 || len(h.l.Claims) != 0 {
				t.Fatal("stale request reached admission")
			}
			cmd.Full = true
			if phase == "lost" {
				cmd.Input.Command = "echo password=private"
			}
			out, err := on.StartProcess(t.Context(), cmd)
			if phase == "normal" && (err != nil || out == nil) || phase != "normal" && (err == nil || out != nil) {
				t.Fatal("unexpected start", err)
			}
			if phase == "lost" {
				commandfixture.Unknown(t, err)
			}
			if _, err = on.StartProcess(t.Context(), cmd); err == nil || selected != 1 || len(h.l.Claims) != 1 {
				t.Fatal("duplicate start")
			}
			p := h.l.Records["operation"].Attempt
			<-p.CollectionDone()
			if phase == "downgrade" || phase == "wrong-mode" {
				if f.Launch.Calls != 0 {
					t.Fatal("disallowed launch")
				}
				if rows, listErr := h.commands.Owned(); listErr != nil || len(rows) != 0 {
					t.Fatal("a command that never ran is listed", rows, listErr)
				}
				return
			}
			rows, listErr := h.commands.Owned()
			if listErr != nil || len(rows) != 1 || rows[0].Folder != "/outside" || commands.begun.Shown != rows[0].Text {
				t.Fatal("missing owner display", listErr)
			}
			if phase == "normal" && rows[0].Text != "private" || phase == "lost" && rows[0].Text != "[REDACTED]" {
				t.Fatal("wrong owner projection")
			}
			if f.Launch.Calls != 1 || f.R.Calls != 1 || publisher.Publishes != 1 || f.Child.Waits.Load() != 1 || commands.begun.Excerpt != (output.CommandExcerpt{}) {
				t.Fatal("lost ownership or exposed private command", p.CollectionErr())
			}
		})
	}
}

func TestConcurrentShellKeepsOneSelectionAndOneChild(t *testing.T) {
	h := newConnectorHarness(t)
	f := h.owned
	h.slot.Lease = f.Lease
	publisher := &commandfixture.Publisher{
		Journal: commandfixture.Journal{Reservation: f.R},
		Digest:  strings.Repeat("c", 64),
		L:       &h.l.Held,
	}
	h.journal = publisher
	entered, resume := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var selections atomic.Int32
	shell := For(New(h.d), h.slot, shellDouble(func(ctx context.Context, lease capabilityport.Execution, _ process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		if selections.Add(1) != 1 || lease != f.Lease {
			return nil, nil, errors.New("unexpected selection")
		}
		close(entered)
		select {
		case <-resume:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		return f.Launch, commandfixture.WorkspaceOf(f.Launch.Seal(), f.Lease.Execution), nil
	})).ForStart(func(context.Context) error { return nil })
	cmd := StartProcessCommand{
		OperationID: "operation",
		CallID:      "call",
		Input: process.ShellInput{
			WorkspaceID: "code",
			RelativeCwd: ".",
		},
	}
	done := make(chan error, 1)
	go func() {
		_, err := shell.StartProcess(ctx, cmd)
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("start ended before selection", err)
	case <-ctx.Done():
		t.Fatal("selection did not begin")
	}
	out, err := shell.StartProcess(ctx, cmd)
	close(resume)
	commandfixture.Unknown(t, err)
	if err := <-done; err != nil || out != nil {
		t.Fatal("only the original start should succeed", err)
	}
	p := h.l.Records["operation"].Attempt
	select {
	case <-p.CollectionDone():
	case <-ctx.Done():
		t.Fatal("collection did not finish")
	}
	var publication string
	var result *process.Completion
	var collected error
	h.l.WithGate(func(repoport.LedgerHeld[*commandcap.Attempt]) {
		publication, result, collected = p.Publication(), p.Result(), p.CollectionErr()
	})
	if selections.Load() != 1 || len(h.l.Claims) != 1 || f.R.Calls != 1 || f.Launch.Calls != 1 ||
		f.Child.Waits.Load() != 1 || publisher.Publishes != 1 || publication != publisher.Digest ||
		result == nil || result.Observation.Handle != f.Child.Handle() {
		t.Fatal("concurrent start lost or duplicated the original child", collected)
	}
}

func TestProjectWithoutAFilterIsUnavailable(t *testing.T) {
	h := newConnectorHarness(t)
	out := h.c.filter(context.Background(), "git status")
	if out != output.ProjectCommand("git status", nil) {
		t.Fatal("projection without a filter", out)
	}
}

func TestRestrictedCommandDisplay(t *testing.T) {
	for _, client := range []identity.Client{identity.ClaudeLocal, identity.ChatGPT} {
		t.Run(string(client), func(t *testing.T) {
			h := newConnectorHarness(t)
			f := h.owned
			h.slot.Served.Client = client
			h.slot.Connection = h.slot.Served.ConnectionID()
			h.slot.Lease = f.Lease
			h.journal = &commandfixture.Publisher{
				Journal: commandfixture.Journal{Reservation: f.R},
				Digest:  strings.Repeat("c", 64),
				L:       &h.l.Held,
			}
			f.Child.Mutate = func(_ int, o *process.Observation) {
				o.Supervisor, o.GroupCleanup = process.SupervisorExited, process.CleanupUnverified
			}
			spy := &spied{Commands: h.commands}
			h.d.Commands = spy
			h.d.Filter = fixedAudit("filtered")
			cmd := named(h, "operation")
			cmd.Input.Command = "pwd"
			shell := For(New(h.d), h.slot, selection(f.Launch, commandfixture.WorkspaceOf(f.Launch.Seal(), f.Lease.Execution), nil)).ForStart(confirmed)
			if _, err := shell.StartProcess(t.Context(), cmd); err != nil {
				t.Fatal(err)
			}
			<-h.l.Records["operation"].Attempt.CollectionDone()
			rows, err := h.commands.Owned()
			if err != nil || spy.begun.Excerpt.Line() != "filtered" {
				t.Fatal(err, spy.begun.Excerpt)
			}
			if client == identity.ChatGPT {
				if len(rows) != 0 || spy.begun.Shown != "" {
					t.Fatal("restricted ChatGPT command appeared", rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].Client != client || rows[0].Text != "filtered" || rows[0].Folder != f.Launch.Seal().Cwd {
				t.Fatal(rows)
			}
		})
	}
}

type shellDouble func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error)

func (s shellDouble) Select(ctx context.Context, params capabilityport.SelectShellParams) (*capabilityport.SelectShellResult, error) {
	prepared, workspace, err := s(ctx, params.Execution, params.Input)
	if err != nil {
		return nil, err
	}
	return &capabilityport.SelectShellResult{
		Prepared:  prepared,
		Workspace: workspace,
	}, nil
}
