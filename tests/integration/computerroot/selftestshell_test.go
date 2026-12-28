package computerroot_test

import (
	"context"
	"testing"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/inbound/desktop/connector"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
)

// This exercises the common foreground entry point with the real connector
// authority owners and synthetic native process, not a live Shell process.
func TestForegroundShellUsesCurrentConnectorOnce(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	request := connectorShellRequest{WorkspaceID: "work", RelativeCwd: ".", Command: "synthetic command"}
	current := connectorEndpointOf(t, s).opened(t).Execution
	wrong := current
	wrong.Generation = "999"
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), wrong, "foreground-wrong", "call-wrong", request, native.selectShell); err == nil {
		t.Fatal("foreign connector execution admitted")
	}
	if native.spawns != 0 || journal.reserves != 0 || len(native.requests) != 0 {
		t.Fatal("wrong owner reached the producer")
	}
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-no-producer", "call-no-producer", request, nil); err == nil {
		t.Fatal("unqualified producer admitted")
	}
	if native.spawns != 0 || journal.reserves != 0 {
		t.Fatal("missing producer caused an effect")
	}
	result, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, native.selectShell)
	if err != nil || result == nil || result.OperationID != "foreground-process" || result.Handle != native.Handle() {
		t.Fatalf("unexpected foreground result: %#v %v", result, err)
	}
	if native.spawns != 1 || journal.reserves != 1 || len(native.requests) != 1 {
		t.Fatal("foreground did not use exactly one original owner")
	}
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, native.selectShell); err == nil {
		t.Fatal("reused foreground operation admitted")
	}
	if native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("foreground operation was replayed")
	}
}

// startQualifiedShell starts one shell process on slot for current outside
// any self-test run.
func (s *computerConnector) startQualifiedShell(ctx context.Context, slot *connectordesktop.Slot, current connectordomain.Execution, operation, call string, request connectorShellRequest, selectLaunch computercapability.ShellSelection) (*processct.StartResponse, error) {
	return s.startQualifiedShellForRun(ctx, slot, current, operation, call, request, selectLaunch, nil)
}

// startQualifiedShellForRun starts one shell process on slot for current as
// run's check, as the self-test shell check wires it, or outside any run
// for a nil run.
func (s *computerConnector) startQualifiedShellForRun(ctx context.Context, slot *connectordesktop.Slot, current connectordomain.Execution, operation, call string, request connectorShellRequest, selectLaunch computercapability.ShellSelection, run *selfTestRunLease) (*processct.StartResponse, error) {
	var owned *processsvc.Run
	if run != nil {
		owned = &processsvc.Run{Workspace: run.Workspace(), Owner: run.Owner(), Owns: func() bool {
			out, _ := s.mutations().selftest.Owns(context.Background(), selftestsvc.OwnsQuery{Run: run})
			return out.Owns
		}}
	}
	return processct.ConnectorShell(s.Commands().Connector().Shell(ctx, processsvc.ShellCommand{Slot: s.SlotPort(slot), OperationID: operation, CallID: call, Input: request,
		Select: processsvc.SelectShell(selectLaunch, processct.ServiceFailure), Run: owned,
		Confirm: func(ctx context.Context) error { return s.Confirm(slot)(ctx, current) }}))
}
