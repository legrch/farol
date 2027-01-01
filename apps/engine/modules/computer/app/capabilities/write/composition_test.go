package write

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestSessionReadsItsRootWhenCalled(t *testing.T) {
	writer, shell := Writer{}, capability.ShellSelection(nil)
	s := New(Deps{Writer: func() Writer { return writer }, Shell: func() (capability.ShellSelection, domain.NativeRefusalReason) { return shell, "" },
		Identity: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} }})
	shell = func(context.Context, capability.Execution, process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	if s.Ledger() != nil || s.Composition() != (client.ConnectorComposition{}) || s.Identity().OwnerID != "owner" {
		t.Fatal("no owner claimed a ledger", s.Composition())
	}
	writer = Writer{Records: unreadRecords{}}
	if s.Ledger() != nil || s.Composition() != (client.ConnectorComposition{Write: true, Shell: true, Foreign: true}) {
		t.Fatal("another root's ledger", s.Ledger(), s.Composition())
	}
	writer.Joined = true
	if s.Ledger() != repo.ConnectorLedger(unreadRecords{}) || s.Composition() != (client.ConnectorComposition{Write: true, Shell: true}) {
		t.Fatal("own ledger", s.Ledger(), s.Composition())
	}
}
