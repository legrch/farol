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
	writer, shell := Writer{}, capabilityport.ShellSelection(nil)
	s := New(Deps{
		Writer:   writerStub(func() Writer { return writer }),
		Shell:    shellStub(func() (capabilityport.ShellSelection, domain.NativeRefusalReason) { return shell, "" }),
		Identity: identityStub(func() clientport.ConnectorIdentity { return clientport.ConnectorIdentity{OwnerID: "owner"} }),
	})
	shell = func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, nil
	}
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
