package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// Without this root's own ledger the operations have no dependencies that
// could admit an effect.
func TestMutationDependenciesNeedTheOwnLedger(t *testing.T) {
	var missing *Connector
	for name, c := range map[string]*Connector{
		"no connector": missing,
		"no owner":     {Dependencies: Dependencies{Identify: func() client.ConnectorIdentity { return client.ConnectorIdentity{} }}},
		"foreign": {Dependencies: Dependencies{Identify: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} },
			Writer: func() Writer { return Writer{Records: connectorRecords{}} }}},
	} {
		if d := c.mutationDependencies(); d.Ledger != nil || d.Gate != nil || d.Repository != nil || d.Valid == nil || d.Unavailable == nil {
			t.Fatal(name, d)
		}
	}
}

func TestWriterOfKeepsEveryOwner(t *testing.T) {
	if got := WriterOf[Records](nil, false, capability.MutationOwners{}); got != (Writer{}) {
		t.Fatal("an absent owner", got)
	}
	var absent *struct{ Records }
	if got := WriterOf(absent, true, capability.MutationOwners{}); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records := &struct{ Records }{}
	writes := capability.MutationOwners{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
	got := WriterOf(records, true, writes)
	if got.Records != Records(records) || !got.Joined || got.Repository != writes.Repository || got.Native != writes.Native || got.Digester != writes.Digester {
		t.Fatal("writer", got)
	}
}
