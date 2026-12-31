package mutation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestObserveReadsTheOriginalAttempt(t *testing.T) {
	h := newMutationHarness(t)
	if _, err := For(h.c, h.slot).Mutate(context.Background(), h.command("op")); err != nil {
		t.Fatal(err)
	}
	readable(h)
	query := ObserveQuery{OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}}
	out, err := For(h.c, h.slot).Observe(context.Background(), query)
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
		// A refusal before the engine stays when the rest of the record left.
		"rested refusal": {&mutationRecord{settled: true, rested: true, failure: refused}, "", refused},
		"other-path":     {&mutationRecord{settled: true, attempt: Fixture{Workspace: "work", Path: "other.md"}.Attempt()}, "COMPUTER_MUTATION_OPERATION_CONFLICT", nil},
		"pending":        {&mutationRecord{pending: true, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "COMPUTER_MUTATION_IN_PROGRESS", nil},
		"ownerless":      {&mutationRecord{settled: true, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "COMPUTER_INVALID_REQUEST", nil},
		"refused":        {&mutationRecord{settled: true, failure: refused, attempt: Fixture{Workspace: "work", Path: "note.md"}.Attempt()}, "", refused},
	} {
		h := newMutationHarness(t)
		readable(h)
		h.l.records["op"] = tc.record
		_, err := For(h.c, h.slot).Observe(context.Background(), ObserveQuery{OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}})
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
	_, err := For(h.c, h.slot).Observe(context.Background(), ObserveQuery{OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "../x"}})
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
}

// A record that left memory is read from the journal, as one of an earlier
// session is.
func TestObserveReadsARestedRecordFromTheJournal(t *testing.T) {
	h := newMutationHarness(t)
	first, err := For(h.c, h.slot).Mutate(context.Background(), h.command("op"))
	if err != nil {
		t.Fatal(err)
	}
	readable(h)
	h.l.records["op"] = &mutationRecord{settled: true, rested: true}
	out, err := For(h.c, h.slot).Observe(context.Background(), ObserveQuery{OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}})
	if err != nil || out.Response.Phase != first.Response.Phase || out.Response.Publication != "durable" {
		t.Fatalf("the journal was not read: %+v %v", out, err)
	}
}

// readable lets the fixture lease read as well as write.
func readable(h *mutationHarness) {
	h.f.lease.p.Grant.Capabilities = []authority.Capability{authority.Read, authority.Write}
	h.f.lease.a.Capabilities = []authority.Capability{authority.Read, authority.Write}
}

// A later session sends the operation again: the journal already holds it under
// the earlier session's binding, so the send admits and runs nothing. It hides
// nothing of that record from the session and leaves nothing to settle.
func TestObserveReadsTheRecordAfterARefusedRepeat(t *testing.T) {
	for name, other := range map[string]string{"the same file": "note.md", "another file": "other.md"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			h := newMutationHarness(t)
			first, err := For(h.c, h.slot).Mutate(ctx, h.command("op"))
			if err != nil {
				t.Fatal(err)
			}
			readable(h)
			// The later session has its own ledger over the same journal.
			h.l.records = map[string]*mutationRecord{}
			repeat := h.command("op")
			repeat.CallID, repeat.Request.Operation = "later", domain.Write{RelativePath: other, Content: "new"}
			var unsettled *Unsettled
			if _, err := For(h.c, h.slot).Mutate(ctx, repeat); !errors.As(err, &unsettled) {
				t.Fatal("the repeat was not answered as an unsettled outcome", err)
			} else {
				boundaryCode(t, unsettled.Cause, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			}
			if !h.l.records["op"].settled {
				t.Fatal("a send that ran nothing is left to settle")
			}
			query := ObserveQuery{OperationID: "op", Request: ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"}}
			out, err := For(h.c, h.slot).Observe(ctx, query)
			if err != nil || out.Response.Origin != first.Response.Origin || out.Response.Phase != first.Response.Phase || out.Response.RelativePath != "note.md" {
				t.Fatalf("the earlier record was not read: %+v %v", out, err)
			}
			// The read of a file the record does not name is still a conflict.
			query.Request.RelativePath = "third.md"
			_, err = For(h.c, h.slot).Observe(ctx, query)
			boundaryCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			// And the session still sends one operation once.
			_, err = For(h.c, h.slot).Mutate(ctx, repeat)
			boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		})
	}
}

func TestObservationNeedsARoutedSlot(t *testing.T) {
	h := newMutationHarness(t)
	h.slot.ready = false
	if _, err := For(h.c, h.slot).observation(context.Background()); err == nil {
		t.Fatal("unrouted slot admitted a read")
	}
	unavailable := errors.New("unavailable")
	h.d.Unavailable = func() error { return unavailable }
	if _, err := For(New(h.d), h.slot).observation(context.Background()); err != unavailable {
		t.Fatal("composition's refusal was not used", err)
	}
}

func TestObservationRefusesAForeignIdentity(t *testing.T) {
	h := newMutationHarness(t)
	out, err := For(h.c, h.slot).observation(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := state.Identity{Scope: state.ScopeConnector, OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	called := false
	inspect := func() error { called = true; return nil }
	for _, change := range []func(*state.Identity){
		func(v *state.Identity) { v.OwnerID = "other" },
		func(v *state.Identity) { v.ProfileID = "other" },
		func(v *state.Identity) { v.ComputerID = "other" },
		func(v *state.Identity) { v.Scope = state.ScopeOwnerSettings },
	} {
		foreign := id
		change(&foreign)
		requireCode(t, out.WithMutationObservation(context.Background(), foreign, "work", "note.md", inspect), "COMPUTER_INVALID_REQUEST")
	}
	requireCode(t, out.WithMutationObservation(context.Background(), id, "work", "../x", inspect), "COMPUTER_INVALID_REQUEST")
	if called {
		t.Fatal("refused observation inspected")
	}
}
