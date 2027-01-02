package write

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestSessionReadsItsRootWhenCalled(t *testing.T) {
	writer, shell := Writer{}, capabilityport.ShellSelector(nil)
	s := New(Deps{
		Writer:   writerStub(func() Writer { return writer }),
		Shell:    shellStub(func() (capabilityport.ShellSelector, domain.NativeRefusalReason) { return shell, "" }),
		Identity: identityStub(func() clientport.ConnectorIdentity { return clientport.ConnectorIdentity{OwnerID: "owner"} }),
	})
	shell = shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, nil
	})
	if s.Ledger() != nil || s.Composition() != (clientport.ConnectorComposition{}) || s.Identity().OwnerID != "owner" {
		t.Fatal("no owner claimed a ledger", s.Composition())
	}
	writer = Writer{Records: unreadRecords{}}
	if s.Ledger() != nil || s.Composition() != (clientport.ConnectorComposition{
		Write:   true,
		Shell:   true,
		Foreign: true,
	}) {
		t.Fatal("another root's ledger", s.Ledger(), s.Composition())
	}
	writer.Joined = true
	if s.Ledger() != repoport.ConnectorLedger(unreadRecords{}) || s.Composition() != (clientport.ConnectorComposition{
		Write: true,
		Shell: true,
	}) {
		t.Fatal("own ledger", s.Ledger(), s.Composition())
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
