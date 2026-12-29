package process

import (
	"context"
	"errors"
	"testing"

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

type unusedLaunch struct {
	Prepared
	discarded bool
}

func (l *unusedLaunch) DiscardUnused() { l.discarded = true }

func TestShellRefusesASealOutsideItsInput(t *testing.T) {
	h := newConnectorHarness(t)
	h.d.Journal = &journalDouble{reservation: h.owned.r}
	cmd := ShellCommand{OperationID: "operation", CallID: "call", Input: process.ShellInput{WorkspaceID: "code", RelativeCwd: "sub"},
		Confirm: func(context.Context) error { return nil }}
	launch := &unusedLaunch{Prepared: h.owned.launch}
	on := For(NewConnector(h.d), h.slot, func(context.Context, Execution, process.ShellInput) (Prepared, ObservationWorkspace, error) {
		return launch, workspaceFixture(h.owned.s, h.owned.lease.execution), nil
	})
	if _, err := on.Shell(context.Background(), cmd); failureOf(t, err).Code != "PROCESS_PREPARATION_SCOPE_REFUSED" {
		t.Fatal("a seal outside the requested cwd was accepted", err)
	}
	if !launch.discarded {
		t.Fatal("unused launch retained")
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
