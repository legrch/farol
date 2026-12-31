package mutation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// unreadRecords is a ledger whose views cannot be read.
type unreadRecords struct{ repo.ConnectorLedger }

func (unreadRecords) Mutations() (repo.Ledger[*Attempt], error) { return nil, errors.New("no view") }

// Without this root's own ledger the operations have no dependencies that
// could admit an effect.
func TestMutationDependenciesNeedTheOwnLedger(t *testing.T) {
	bare := Session{Valid: func(string) bool { return true }, Unavailable: func() error { return errors.New("unavailable") }}
	owner := bare
	owner.Clock = func() port.Clock { return nil }
	owner.Identify = func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} }
	foreign, unread := owner, owner
	foreign.Writer = func() Writer { return Writer{Records: unreadRecords{}} }
	unread.Writer = func() Writer { return Writer{Records: unreadRecords{}, Joined: true} }
	for name, s := range map[string]Session{"no connector": bare, "no owner": owner, "foreign": foreign, "unread": unread} {
		if d := s.dependencies(); d.Ledger != nil || d.Engine != nil || d.Digester != nil || d.Valid == nil || d.Unavailable == nil {
			t.Fatal(name, d)
		}
	}
}

func TestSessionReadsItsRootWhenCalled(t *testing.T) {
	writer, shell := Writer{}, capability.ShellSelection(nil)
	s := Session{Writer: func() Writer { return writer }, Shell: func() (capability.ShellSelection, process.NativeRefusalReason) { return shell, "" },
		Identify: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} }}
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

func TestWriterOfKeepsEveryOwner(t *testing.T) {
	if got := WriterOf[Records](nil, false, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner", got)
	}
	var absent *struct{ Records }
	if got := WriterOf(absent, true, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records := &struct{ Records }{}
	engine, digester := &struct{ capability.MutationEngine }{}, struct{ client.MutationDigester }{}
	got := WriterOf(records, true, engine, digester)
	if got.Records != Records(records) || !got.Joined || got.Engine != capability.MutationEngine(engine) || got.Digester != client.MutationDigester(digester) {
		t.Fatal("writer", got)
	}
}

func TestEditingAndServingTheRootAreDistinct(t *testing.T) {
	w := Writer{Joined: true}
	if w.Editing() || w.Serves() {
		t.Fatal("absent ledger")
	}
	w = Writer{Records: unreadRecords{}}
	if !w.Editing() || w.Serves() {
		t.Fatal("foreign ledger")
	}
	w.Joined = true
	if !w.Editing() || !w.Serves() {
		t.Fatal("joined ledger")
	}
}
