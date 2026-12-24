package selftest

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type processFake struct{ config ShellConfig }

func (*processFake) Start(context.Context) (*client.SelfTestShellStarted, error)    { return nil, nil }
func (*processFake) Read(context.Context) (*client.SelfTestShellRead, error)        { return nil, nil }
func (*processFake) Cancel(context.Context) (*client.SelfTestShellCancelled, error) { return nil, nil }
func (*processFake) Bind(ShellStart) bool                                           { return true }

func shellConnector(slot *slotFake, confirmed *[]domain.Execution) Connector {
	return Connector{Slot: slot,
		Launch: func() capability.ShellSelection {
			return func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
				return nil, nil, nil
			}
		},
		Confirm: func(_ context.Context, e domain.Execution) error {
			*confirmed = append(*confirmed, e)
			return nil
		},
		Bridge: Bridge{Shell: func(config ShellConfig) Process { return &processFake{config: config} }}}
}

func TestNewShellRefusesAnIncompleteSelection(t *testing.T) {
	var confirmed []domain.Execution
	absent := guardedSlot()
	absent.present = false
	noLaunch := shellConnector(guardedSlot(), &confirmed)
	noLaunch.Launch = func() capability.ShellSelection { return nil }
	c := shellConnector(guardedSlot(), &confirmed)
	for name, test := range map[string]struct {
		connector                                Connector
		workspace, operation, call, cancellation string
		kind                                     selftestsvc.ShellKind
	}{
		"zero":        {Connector{}, "work", "op", "call", "cancel", selftestsvc.ShellQuick},
		"absent slot": {shellConnector(absent, &confirmed), "work", "op", "call", "cancel", selftestsvc.ShellQuick},
		"no launch":   {noLaunch, "work", "op", "call", "cancel", selftestsvc.ShellQuick},
		"workspace":   {c, "", "op", "call", "cancel", selftestsvc.ShellQuick},
		"operation":   {c, "work", "", "call", "cancel", selftestsvc.ShellQuick},
		"call":        {c, "work", "op", "", "cancel", selftestsvc.ShellQuick},
		"cancel":      {c, "work", "op", "call", "", selftestsvc.ShellQuick},
		"same":        {c, "work", "op", "call", "op", selftestsvc.ShellQuick},
		"kind":        {c, "work", "op", "call", "cancel", 0},
	} {
		check, err := test.connector.NewShell(test.workspace, test.operation, test.call, test.cancellation, test.kind)
		failure, ok := err.(*processct.Failure)
		if check != nil || !ok || *failure != (processct.Failure{Code: "PROCESS_INPUT_INVALID", Outcome: "refused", Retry: "never"}) {
			t.Fatal(name, check, err)
		}
	}
}

// The check keeps the execution it was selected under, and without a ledger
// owner it cannot be run: unknown alone, refused inside a run.
func TestShellCheckKeepsItsSelectedExecution(t *testing.T) {
	var confirmed []domain.Execution
	slot := guardedSlot()
	selected := slot.execution
	check, err := shellConnector(slot, &confirmed).NewShell("work", "op", "call", "cancel", selftestsvc.ShellCancel)
	if err != nil {
		t.Fatal(err)
	}
	config := check.Process().(*processFake).config
	if !config.Cancellable || config.Start == nil || config.Read == nil || config.Cancel == nil {
		t.Fatalf("%+v", config)
	}
	slot.execution = domain.Execution{TaskEpoch: "8"}
	if config.Confirm(context.Background()) != nil || len(confirmed) != 1 || confirmed[0] != selected {
		t.Fatal("confirmed another execution", confirmed)
	}
	if out := check.Check(context.Background()); out != (selftestsvc.CheckShellResult{Status: "unknown", Operation: "op"}) {
		t.Fatalf("%+v", out)
	}
	if out := check.CheckForRun(context.Background(), nil); out != (selftestsvc.CheckShellResult{Status: "fail", Code: "PROCESS_UNAVAILABLE"}) {
		t.Fatalf("%+v", out)
	}
}
