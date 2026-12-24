package container

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Real registered connector methods and Computer/process owners. The endpoint,
// native producer, physical observation and durable repository are doubles.
// No shell, OS process, socket, native qualification or external caller runs.
type processWireNative struct {
	*connectorProcessNativeDouble
	requests     []connectorShellRequest
	cancels      int
	cancelIO     func()
	cancelErr    error
	cancelStatus processsvc.CancelStatus
	selection    computercapability.ShellSelection
}

func (n *processWireNative) selectShell(ctx context.Context, lease processsvc.Execution, request connectorShellRequest) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
	n.requests = append(n.requests, request)
	if n.selection != nil {
		return n.selection(ctx, lease, request)
	}
	_, _, err := n.selectLaunch(ctx, lease)
	return n, n, err
}

func (n *processWireNative) Spawn(ctx context.Context, request processsvc.SpawnRequest) (processsvc.Child, error) {
	if _, err := n.connectorProcessNativeDouble.Spawn(ctx, request); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *processWireNative) Cancel(context.Context) (*processsvc.CancelReceipt, error) {
	if !n.unlocked() {
		return nil, errors.New("cancel under owners")
	}
	n.cancels++
	if n.cancelIO != nil {
		n.cancelIO()
	}
	if n.cancelErr != nil {
		return nil, n.cancelErr
	}
	status := n.cancelStatus
	if status == "" {
		status = processsvc.CancelRequested
	}
	return &processsvc.CancelReceipt{Handle: n.Handle(), Status: status}, nil
}

func processWireFixture(t *testing.T) (*computerConnector, *connectorProcessJournalDouble, *processWireNative, wire.ComputerConnectorOpen) {
	t.Helper()
	return processWireFixtureWithPolicy(t, authority.FilePolicy(""))
}

func processWireFixtureWithPolicy(t *testing.T, policy authority.FilePolicy) (*computerConnector, *connectorProcessJournalDouble, *processWireNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, journal, native, launch := connectorProcessFixture(t)
	access.approval.FilePolicy = policy
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	connectorClose(t, s)
	n := &processWireNative{connectorProcessNativeDouble: native}
	s.root.processes = n.selectShell
	connectorOpen(t, s, "wire-open", launch)
	return s, journal, n, launch
}
