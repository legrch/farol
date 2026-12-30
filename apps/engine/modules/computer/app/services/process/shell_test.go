package process

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestShellChecksItsInputBeforeTheSlot(t *testing.T) {
	h := newConnectorHarness(t)
	confirmed := 0
	cmd := ShellCommand{OperationID: "operation", CallID: "call", Input: process.ShellInput{WorkspaceID: "code", RelativeCwd: "../x"},
		Confirm: func(context.Context) error { confirmed++; return nil }}
	on := For(h.c, h.slot, func(context.Context, Execution, process.ShellInput) (Prepared, ObservationWorkspace, error) {
		return nil, nil, nil
	})
	if _, err := on.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("escaping cwd")
	}
	cmd.Input.RelativeCwd, cmd.Run = ".", &Run{Workspace: "other"}
	if _, err := on.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || confirmed != 0 {
		t.Fatal("run outside its workspace")
	}
	cmd.Run, cmd.Confirm = nil, func(context.Context) error { return errors.New("crossed") }
	if _, err := on.Shell(context.Background(), cmd); err == nil || err.Error() != "crossed" {
		t.Fatal("slot confirmation error was not kept", err)
	}
}

func TestShellRefusesASealOutsideItsInput(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	cmd := ShellCommand{OperationID: "operation", CallID: "call", Input: process.ShellInput{WorkspaceID: "code", RelativeCwd: "sub"},
		Confirm: func(context.Context) error { return nil }}
	on := For(NewConnector(h.d), h.slot, func(context.Context, Execution, process.ShellInput) (Prepared, ObservationWorkspace, error) {
		return h.owned.launch, workspaceFixture(h.owned.s, h.owned.lease.execution), nil
	})
	if _, err := on.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_PREPARATION_SCOPE_REFUSED" {
		t.Fatal("a seal outside the requested cwd was accepted", err)
	}
}

func TestShellWithoutASelectionReachesNothing(t *testing.T) {
	h := newConnectorHarness(t)
	cmd := ShellCommand{OperationID: "operation", CallID: "call", Input: process.ShellInput{WorkspaceID: "code", RelativeCwd: "."},
		Confirm: func(context.Context) error { t.Fatal("the slot was asked"); return nil }}
	if _, err := For(h.c, h.slot, nil).Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" || len(h.l.claims) != 0 {
		t.Fatal("a shell ran without a selection", err)
	}
}

func fullGrant(e *execution) {
	e.p.MutationOwnership = authority.TaskOwnership
	e.p.Grant.Commands, e.a.Commands = authority.FullCommands, authority.FullCommands
	e.p.Grant.Network, e.a.Network = authority.ApprovedNetwork, authority.ApprovedNetwork
	e.p.Grant.Capabilities, e.a.Capabilities = []authority.Capability{authority.Shell}, []authority.Capability{authority.Shell}
	e.p.Grant.Workspaces, e.a.Workspaces = nil, nil
}

func TestFullStartConsumesOneAttemptEvenWhenAnswerIsLost(t *testing.T) {
	for _, phase := range []string{"normal", "lost", "downgrade", "wrong-mode"} {
		t.Run(phase, func(t *testing.T) {
			h := newConnectorHarness(t)
			f := h.owned
			fullGrant(f.lease.execution)
			f.child.mutate = func(_ int, o *Observation) { o.Supervisor, o.DescendantCleanup = SupervisorExited, CleanupUnverified }
			h.slot.commands, h.slot.lease = authority.FullCommands, f.lease
			publisher := &publisherDouble{journalDouble: journalDouble{reservation: f.r}, digest: strings.Repeat("c", 64), l: h.l}
			h.d.Journal = publisher
			if phase != "wrong-mode" {
				f.launch.seal = Seal{Digest: f.launch.seal.Digest, Full: true, Write: true, Cwd: "/outside"}
			}
			if phase == "lost" {
				f.launch.after = func() { f.lease.closed = true }
			}
			if phase == "downgrade" {
				f.r.before = func() { f.lease.a.Commands = authority.WorkspaceCommands }
			}
			selected := 0
			on := For(NewConnector(h.d), h.slot, func(_ context.Context, l Execution, in process.ShellInput) (Prepared, ObservationWorkspace, error) {
				selected++
				if !in.Write || l != f.lease {
					t.Fatal("wrong write classification or lease")
				}
				return f.launch, nil, nil
			})
			cmd := ShellCommand{OperationID: "operation", CallID: "call", Input: process.ShellInput{Command: "private", RelativeCwd: "/outside"}, Confirm: func(context.Context) error { return nil }}
			if _, err := on.Shell(t.Context(), cmd); failureOf(t, err).Code != "PROCESS_ACCESS_MISMATCH" || selected != 0 || len(h.l.claims) != 0 {
				t.Fatal("stale request reached admission")
			}
			cmd.Full = true
			out, err := on.Shell(t.Context(), cmd)
			if phase == "normal" && (err != nil || out == nil) || phase != "normal" && (err == nil || out != nil) {
				t.Fatal("unexpected start", err)
			}
			if phase == "lost" {
				unknown(t, err)
			}
			if _, err = on.Shell(t.Context(), cmd); err == nil || selected != 1 || len(h.l.claims) != 1 {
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
			if f.launch.calls != 1 || f.r.calls != 1 || publisher.publishes != 1 || f.child.waits.Load() != 1 || p.auditCommand.excerpt.Text != "" {
				t.Fatal("lost ownership or exposed private command", p.collectionErr)
			}
		})
	}
}

func TestFullRetainedReadAndAuditAfterWithdrawal(t *testing.T) {
	result, current, e, _, clock := retainedFixture([]byte("private"), []byte("private"))
	result.Intent.Seal = Seal{Digest: result.Intent.Seal.Digest, Full: true, Write: true, Cwd: "/outside"}
	fullGrant(e)
	result.Observation.Supervisor, result.Observation.DescendantCleanup = SupervisorExited, CleanupUnverified
	o, err := newRetainedObserver(result, current, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	query := OutputCommand{Handle: result.Observation.Handle}
	if out, err := o.Read(t.Context(), query); err != nil || string(out.Observation.Stdout) != "private" {
		t.Fatal("folderless read", err)
	}
	e.a.Commands = authority.WorkspaceCommands
	if out, err := o.Read(t.Context(), query); err == nil || out != nil {
		t.Fatal("read after withdrawal")
	}
	audit, ok := process.ProjectTerminalAudit(result)
	details, found := projectTerminalDetails(result, AuditCommand{}, func(string) (string, error) { t.Fatal("full output reached filter"); return "", nil }, measured{})
	if !ok || !found || audit.Mode != "full" || details.Stdout.Text != "" || details.Stderr.Text != "" {
		t.Fatal("unsafe audit")
	}
}
