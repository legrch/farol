package execution

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func TestApplyMovesOnlyTheCapturedPairAndWritesVerified(t *testing.T) {
	s, r := bindFixture(t, "apply")
	result, err := s.Apply(context.Background(), ApplyCommand{})
	if err != nil || result == nil || result.Result != (Result{Phase: "verified"}) || r.phase != "verified" || r.reject || len(r.trees) != 2 || r.trees[client.EntryApp].build != r.request.Target || r.trees[client.EntryPrevious].build != r.request.Source {
		t.Fatalf("apply result=%#v err=%v state=%#v", result, err, r)
	}
	want := []string{"entries", "verify:0:alpha-1", "verify:1:alpha-2", "prepare", "exchange:0:1", "verify:1:alpha-1", "fence", "rename:1:2", "write:new_installed", "matches", "write:verified"}
	if !reflect.DeepEqual(r.trace, want) {
		t.Fatalf("order: %v", r.trace)
	}
}

func TestRejectedTargetRestoresSourceBeforeSettledResult(t *testing.T) {
	s, r := bindFixture(t, "apply")
	r.match = false
	result, err := s.Apply(context.Background(), ApplyCommand{})
	if err != nil || result == nil || result.Result != (Result{Phase: "rolled_back", Code: "target_verification"}) || !r.reject || r.phase != "rolled_back" || len(r.trees) != 2 || r.trees[client.EntryApp].build != r.request.Source || r.trees[client.EntryFailed].build != r.request.Target {
		t.Fatalf("settlement=%#v err=%v state=%#v", result, err, r)
	}
	want := []string{"read", "entries", "verify:2:alpha-1", "write:rollback_started", "fence", "exchange:0:2", "fence", "rename:2:3", "reject", "verify:0:alpha-1", "write:rolled_back"}
	if !reflect.DeepEqual(r.trace[10:], want) {
		t.Fatalf("rejection order: %v", r.trace)
	}
}

func TestTargetVerificationReadErrorRollsBackKnownPair(t *testing.T) {
	s, r := bindFixture(t, "apply")
	r.before = func(name string) error {
		if name == "matches" {
			return errors.New("verification I/O failure")
		}
		return nil
	}
	result, err := s.Apply(context.Background(), ApplyCommand{})
	if err != nil || result == nil || result.Result.Phase != "rolled_back" || result.Result.Code != "apply_failed" || r.trees[client.EntryApp].build != r.request.Source || r.phase != "rolled_back" {
		t.Fatal("known pair was not restored after verification error", result, err, r.trace)
	}
}

func TestApplyPreflightRefusesWithoutEffects(t *testing.T) {
	for _, kind := range []string{"app", "staged", "previous", "failed", "rejected", "device", "source-tree", "target-tree", "journal"} {
		t.Run(kind, func(t *testing.T) {
			s, r := bindFixture(t, "apply")
			code := "operation_exists"
			switch kind {
			case "app":
				delete(r.trees, client.EntryApp)
				code = "app_missing"
			case "staged":
				delete(r.trees, client.EntryStaged)
				code = "staged_missing"
			case "previous":
				r.trees[client.EntryPrevious] = r.trees[client.EntryApp]
			case "failed":
				r.trees[client.EntryFailed] = r.trees[client.EntryStaged]
			case "rejected":
				r.reject = true
			case "device":
				tree := r.trees[client.EntryStaged]
				tree.identity.Device = "2"
				r.trees[client.EntryStaged] = tree
				code = "exchange_unsupported"
			case "source-tree", "target-tree":
				entry := client.EntryApp
				if kind == "target-tree" {
					entry = client.EntryStaged
				}
				tree := r.trees[entry]
				tree.build.Digest = "different"
				r.trees[entry] = tree
				code = "tree"
			case "journal":
				r.phase = "prepared"
			}
			before := make(map[client.HelperRecoveryEntry]treeFixture)
			for k, v := range r.trees {
				before[k] = v
			}
			result, err := s.Apply(context.Background(), ApplyCommand{})
			if result != nil {
				t.Fatal("refusal returned result")
			}
			failureFixture(t, err, code, "refused", false, false)
			if !reflect.DeepEqual(r.trees, before) || kind != "journal" && r.phase != "" {
				t.Fatal("preflight changed policy state")
			}
		})
	}
}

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
