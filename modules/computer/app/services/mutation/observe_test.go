package mutation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

func TestObserveReadsTheOriginalAttempt(t *testing.T) {
	h := newMutationHarness(t)
	if _, err := h.c.Mutate(context.Background(), h.command("op")); err != nil {
		t.Fatal(err)
	}
	readable(h)
	query := ObserveQuery{Slot: h.slot, OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}}
	out, err := h.c.Observe(context.Background(), query)
	if err != nil || out.Response.OperationID != "op" || out.Response.WorkspaceID != "work" {
		t.Fatal("observed another operation")
	}
}

func TestObserveRefusesFromTheLedger(t *testing.T) {
	refused := errors.New("refused")
	for name, tc := range map[string]struct {
		record *mutationRecord
		code   string
		raw    error
	}{
		"other-kind": {&mutationRecord{settled: true}, "COMPUTER_MUTATION_OPERATION_CONFLICT", nil},
		"other-path": {&mutationRecord{settled: true, attempt: Fixture{Workspace: "work", Path: "other.md"}.Attempt()}, "COMPUTER_MUTATION_OPERATION_CONFLICT", nil},
		"pending":    {&mutationRecord{pending: true, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "COMPUTER_MUTATION_IN_PROGRESS", nil},
		"ownerless":  {&mutationRecord{settled: true, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "COMPUTER_INVALID_REQUEST", nil},
		"refused":    {&mutationRecord{settled: true, failure: refused, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "", refused},
	} {
		h := newMutationHarness(t)
		readable(h)
		h.l.records["op"] = tc.record
		_, err := h.c.Observe(context.Background(), ObserveQuery{Slot: h.slot, OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}})
		if tc.raw != nil {
			if err != tc.raw {
				t.Fatal(name, err)
			}
			continue
		}
		boundaryCode(t, err, tc.code)
	}
}

func TestObserveChecksItsInputFirst(t *testing.T) {
	h := newMutationHarness(t)
	_, err := h.c.Observe(context.Background(), ObserveQuery{Slot: h.slot, OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "../x"}})
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
}

// readable lets the fixture lease read as well as write.
func readable(h *mutationHarness) {
	h.f.lease.p.Grant.Capabilities = []authority.Capability{authority.Read, authority.Write}
	h.f.lease.a.Capabilities = []authority.Capability{authority.Read, authority.Write}
}
