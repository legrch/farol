package execution

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"reflect"
	"testing"
)

func TestAutomaticRollbackNeverDisplacesReplacementOrCompletesWithoutRecord(t *testing.T) {
	for _, kind := range []string{"replacement", "record-unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, r := bindFixture(t, "apply")
			r.match = false
			if kind == "replacement" {
				r.after = func(name string) {
					if name == "matches" {
						tree := r.trees[client.EntryApp]
						tree.identity.Inode = "303"
						r.trees[client.EntryApp] = tree
					}
				}
			} else {
				r.before = func(name string) error {
					if name == "reject" {
						return &release.HelperRecoveryFailure{Code: "record_unknown", Phase: "refused", Uncertain: true}
					}
					return nil
				}
			}
			result, err := s.Apply(context.Background(), ApplyCommand{})
			if result != nil || r.reject || r.phase == "rolled_back" {
				t.Fatal("unsettled automatic rollback returned terminal result")
			}
			if kind == "replacement" {
				failureFixture(t, err, "target_uncertain", "new_installed", false, true)
				if r.trees[client.EntryApp].identity.Inode != "303" || r.trees[client.EntryPrevious].build != r.request.Source {
					t.Fatal("replacement displaced")
				}
			} else {
				failureFixture(t, err, "record_unknown", "rollback_started", false, true)
				if r.trees[client.EntryApp].build != r.request.Source || r.trees[client.EntryFailed].build != r.request.Target {
					t.Fatal("failed target custody lost")
				}
			}
		})
	}
}

func TestManualRollbackRequiresTerminalPhaseAndPreservesFailedTarget(t *testing.T) {
	for _, phase := range []string{"verified", "completed", "launch_requested"} {
		t.Run(phase, func(t *testing.T) {
			s, r := bindFixture(t, "rollback")
			r.phase = phase
			result, err := s.Rollback(context.Background(), RollbackCommand{})
			if err != nil || result == nil || result.Result != (Result{Phase: "rolled_back"}) || r.reject || len(r.trees) != 2 || r.trees[client.EntryApp].build != r.request.Source || r.trees[client.EntryFailed].build != r.request.Target {
				t.Fatalf("rollback=%#v err=%v state=%#v", result, err, r)
			}
			want := []string{"read", "entries", "verify:0:alpha-2", "verify:2:alpha-1", "write:rollback_started", "fence", "exchange:0:2", "fence", "rename:2:3", "verify:0:alpha-1", "write:rolled_back"}
			if !reflect.DeepEqual(r.trace, want) {
				t.Fatalf("rollback order: %v", r.trace)
			}
		})
	}
}

func TestRollbackRefusesAmbiguousPhasePairAndIncompatiblePredecessor(t *testing.T) {
	for _, kind := range []string{"prepared", "rollback_started", "rolled_back", "unknown", "missing", "staged", "failed", "rejected", "incompatible"} {
		t.Run(kind, func(t *testing.T) {
			s, r := bindFixture(t, "rollback")
			code := "rollback_pair"
			switch kind {
			case "prepared", "rollback_started", "rolled_back", "unknown":
				r.phase = kind
				code = "rollback_phase"
			case "missing":
				delete(r.trees, client.EntryPrevious)
			case "staged":
				r.trees[client.EntryStaged] = r.trees[client.EntryPrevious]
			case "failed":
				r.trees[client.EntryFailed] = r.trees[client.EntryApp]
			case "rejected":
				r.reject = true
			case "incompatible":
				s.request.Source.Version = "0.1.9"
				code = "predecessor_state_unqualified"
			}
			result, err := s.Rollback(context.Background(), RollbackCommand{})
			if result != nil {
				t.Fatal("refusal returned result")
			}
			phase := "verified"
			if code != "rollback_pair" {
				phase = "refused"
			}
			failureFixture(t, err, code, phase, false, false)
			for _, call := range r.trace {
				if call != "read" && call != "entries" {
					t.Fatalf("unsafe phase/pair reached %s", call)
				}
			}
		})
	}
}
