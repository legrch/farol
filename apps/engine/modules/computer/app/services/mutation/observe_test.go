package mutation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestObserveReadsTheOriginalAttempt(t *testing.T) {
	h := newMutationHarness(t)
	if _, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("op")); err != nil {
		t.Fatal(err)
	}
	readable(h)
	query := ObserveMutationQuery{
		OperationID: "op",
		Request: ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "note.md",
		},
	}
	out, err := For(h.c, h.slot).ObserveMutation(context.Background(), query)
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
		"rested refusal": {&mutationRecord{
			settled: true,
			rested:  true,
			failure: refused,
		}, "", refused},
		"other-path": {&mutationRecord{
			settled: true,
			attempt: attempted(t, "work", "other.md"),
		}, "COMPUTER_MUTATION_OPERATION_CONFLICT", nil},
		"pending": {&mutationRecord{
			pending: true,
			attempt: attempted(t, "work", "note.md"),
		}, "COMPUTER_MUTATION_IN_PROGRESS", nil},
		"ownerless": {&mutationRecord{
			settled: true,
			attempt: attempted(t, "work", "note.md"),
		}, "COMPUTER_INVALID_REQUEST", nil},
		"refused": {&mutationRecord{
			settled: true,
			failure: refused,
			attempt: attempted(t, "work", "note.md"),
		}, "", refused},
	} {
		h := newMutationHarness(t)
		readable(h)
		h.l.records["op"] = tc.record
		_, err := For(h.c, h.slot).ObserveMutation(context.Background(), ObserveMutationQuery{
			OperationID: "op",
			Request: ConnectorObservation{
				WorkspaceID:  "work",
				RelativePath: "note.md",
			},
		})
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
	_, err := For(h.c, h.slot).ObserveMutation(context.Background(), ObserveMutationQuery{
		OperationID: "op",
		Request: ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "../x",
		},
	})
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
}

// A record that left memory is read from the journal, as one of an earlier
// session is.
func TestObserveReadsARestedRecordFromTheJournal(t *testing.T) {
	h := newMutationHarness(t)
	first, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("op"))
	if err != nil {
		t.Fatal(err)
	}
	readable(h)
	h.l.records["op"] = &mutationRecord{
		settled: true,
		rested:  true,
	}
	out, err := For(h.c, h.slot).ObserveMutation(context.Background(), ObserveMutationQuery{
		OperationID: "op",
		Request: ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "note.md",
		},
	})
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
	for name, other := range map[string]string{
		"the same file": "note.md",
		"another file":  "other.md",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			h := newMutationHarness(t)
			first, err := For(h.c, h.slot).MutateWorkspace(ctx, h.command("op"))
			if err != nil {
				t.Fatal(err)
			}
			readable(h)
			// The later session has its own ledger over the same journal.
			h.l.records = map[string]*mutationRecord{}
			repeat := h.command("op")
			repeat.CallID, repeat.Request.Operation = "later", mutation.Write{
				RelativePath: other,
				Content:      "new",
			}
			var unsettled *Unsettled
			if _, err := For(h.c, h.slot).MutateWorkspace(ctx, repeat); !errors.As(err, &unsettled) {
				t.Fatal("the repeat was not answered as an unsettled outcome", err)
			} else {
				boundaryCode(t, unsettled.Cause, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			}
			if !h.l.records["op"].settled {
				t.Fatal("a send that ran nothing is left to settle")
			}
			query := ObserveMutationQuery{
				OperationID: "op",
				Request: ConnectorObservation{
					WorkspaceID:  "work",
					RelativePath: "note.md",
				},
			}
			out, err := For(h.c, h.slot).ObserveMutation(ctx, query)
			if err != nil || out.Response.Origin != first.Response.Origin || out.Response.Phase != first.Response.Phase || out.Response.RelativePath != "note.md" {
				t.Fatalf("the earlier record was not read: %+v %v", out, err)
			}
			// The read of a file the record does not name is still a conflict.
			query.Request.RelativePath = "third.md"
			_, err = For(h.c, h.slot).ObserveMutation(ctx, query)
			boundaryCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
			// And the session still sends one operation once.
			_, err = For(h.c, h.slot).MutateWorkspace(ctx, repeat)
			boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
		})
	}
}

func TestObservationNeedsARoutedSlot(t *testing.T) {
	h := newMutationHarness(t)
	h.slot.ready = false
	if _, err := For(h.c, h.slot).observation(context.Background(), identityOf("owner")()); err == nil {
		t.Fatal("unrouted slot admitted a read")
	}
	unavailable := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	if _, err := For(New(h.d), h.slot).observation(context.Background(), identityOf("owner")()); !reflect.DeepEqual(err, unavailable) {
		t.Fatal("wrong authority refusal", err)
	}
}

func TestObservationRefusesAForeignIdentity(t *testing.T) {
	h := newMutationHarness(t)
	out, err := For(h.c, h.slot).observation(context.Background(), identityOf("owner")())
	if err != nil {
		t.Fatal(err)
	}
	id := mutation.Identity{
		Scope:       mutation.ScopeConnector,
		OperationID: "op",
		OwnerID:     "owner",
		ProfileID:   "profile",
		ComputerID:  "computer",
	}
	called := false
	inspect := func() error { called = true; return nil }
	for _, change := range []func(*mutation.Identity){
		func(v *mutation.Identity) { v.OwnerID = "other" },
		func(v *mutation.Identity) { v.ProfileID = "other" },
		func(v *mutation.Identity) { v.ComputerID = "other" },
		func(v *mutation.Identity) { v.Scope = mutation.ScopeOwnerSettings },
	} {
		foreign := id
		change(&foreign)
		requireCode(t, out.WithMutationObservation(context.Background(), capabilityport.WithMutationObservationParams{
			Identity:     foreign,
			WorkspaceID:  "work",
			RelativePath: "note.md",
			Inspect:      inspect,
		}), "COMPUTER_INVALID_REQUEST")
	}
	requireCode(t, out.WithMutationObservation(context.Background(), capabilityport.WithMutationObservationParams{
		Identity:     id,
		WorkspaceID:  "work",
		RelativePath: "../x",
		Inspect:      inspect,
	}), "COMPUTER_INVALID_REQUEST")
	if called {
		t.Fatal("refused observation inspected")
	}
}

func TestObserveHidesAnotherClientsEditBeforeItsTargetOrOutcome(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		for _, mode := range []string{"done", "denied", "pending", "unknown", "stored", "repeat"} {
			t.Run(string(owner)+"/"+mode, func(t *testing.T) {
				h := newMutationHarness(t)
				h.slot.caller = owner
				other := *h.slot
				other.caller = identity.ClaudeLocal
				if owner == identity.ClaudeLocal {
					other.caller = identity.ChatGPT
				}
				if mode == "denied" {
					h.slot.denied = errors.New("private refusal")
				}
				if mode == "unknown" {
					h.f.store.saveErr = errors.New("lost acknowledgement")
				}
				ctx := t.Context()
				response, err := For(h.c, h.slot).MutateWorkspace(ctx, h.command("op"))
				if mode == "denied" {
					if err != h.slot.denied {
						t.Fatal("expected the original refusal", err)
					}
				} else if mode == "unknown" {
					if err != nil || response.Response.Publication != "memory_only" {
						t.Fatal("expected a lost acknowledgement", response, err)
					}
				} else if err != nil || response.Response.Origin.Client != owner {
					t.Fatal("wrong client at admission", response, err)
				}
				readable(h)
				switch mode {
				case "stored", "repeat":
					h.l.records = map[string]*mutationRecord{}
				case "pending":
					h.l.records["op"].pending = true
				}
				if mode == "repeat" {
					_, err = For(h.c, &other).MutateWorkspace(ctx, h.command("op"))
					var repeated *Unsettled
					if !errors.As(err, &repeated) {
						t.Fatal("admitted a foreign repeat", err)
					}
					boundaryCode(t, repeated.Cause, "COMPUTER_MUTATION_OPERATION_CONFLICT")
				}
				for _, path := range []string{"note.md", "other.md"} {
					query := ObserveMutationQuery{
						OperationID: "op",
						Request: ConnectorObservation{
							WorkspaceID:  "work",
							RelativePath: path,
						},
					}
					got, err := For(h.c, &other).ObserveMutation(ctx, query)
					if got != nil {
						t.Fatal("disclosed a foreign edit", got)
					}
					boundaryCode(t, err, "COMPUTER_MUTATION_OPERATION_NOT_FOUND")
				}
				if mode == "done" {
					_, err = For(h.c, &other).MutateWorkspace(ctx, h.command("op"))
					boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
				}
			})
		}
	}
}
