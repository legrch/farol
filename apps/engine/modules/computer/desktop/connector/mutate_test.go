package connector

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The Settings and connector mutation paths share this one mapping.
func TestMutationOutcomeTable(t *testing.T) {
	raw := errors.New("raw")
	for name, tc := range map[string]struct {
		err          error
		status, code string
	}{
		"mutation":         {&mutationct.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant"}, "refused", "AUTHORITY_PATH_DENIED"},
		"mutation-unknown": {&mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
		"workspace":        {workspacect.StoreUnavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"authority":        {fmt.Errorf("wrapped: %w", authority.Fail("AUTHORITY_EXPIRED", "task-grant")), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := classifiedOutcome(nil, tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code {
			t.Fatal(name, out, err)
		}
	}
	if out, err := classifiedOutcome(nil, raw); out != nil || err != raw {
		t.Fatal("an unclassified error was mapped")
	}
	if out, err := classifiedOutcome(map[string]string{"a": "b"}, nil); err != nil || out.Status != "ok" {
		t.Fatal("result", out, err)
	}
}

func TestConnectorMutationOutcomeKeepsUnsettledUnknown(t *testing.T) {
	out, err := mutationOutcome(nil, &mutationsvc.Unsettled{Cause: &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED"}})
	if err != nil || out.Status != "unknown" || out.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("unsettled attempt became a refusal", out, err)
	}
}

func TestMutationMethodsNeedTheirParts(t *testing.T) {
	if (Mutation{}).Methods() != nil {
		t.Fatal("methods without parts")
	}
	if _, err := MutationResult(slotStub{}, "call", "op", "work", "note.md", nil, nil); err == nil {
		t.Fatal("empty result accepted")
	}
}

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
	if got := WriterOf(nil, false, capability.MutationOwners{}); got != (Writer{}) {
		t.Fatal("an absent owner", got)
	}
	records := struct{ Records }{}
	writes := capability.MutationOwners{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
	got := WriterOf(records, true, writes)
	if got.Records != Records(records) || !got.Joined || got.Repository != writes.Repository || got.Native != writes.Native || got.Digester != writes.Digester {
		t.Fatal("writer", got)
	}
}
