package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

// The port adapter must hand the visitor every field of the store's own value
// while the same lock is held, and return the store's errors unchanged.
func TestInspectorMapsClosedInspectionAndKeepsTheLock(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	var direct []byte
	if err := WithClosedInspection(context.Background(), f.root, testBinding, digest, func(v ClosedInspection) error {
		direct, err = json.Marshal(v)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	visits := 0
	binding := inspection.AccessBinding{ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID}
	err = Inspector{}.InspectAccess(context.Background(), f.root, binding, digest, func(v inspection.AccessInspection) error {
		visits++
		mapped, err := json.Marshal(v)
		if err != nil || string(mapped) != string(direct) {
			t.Fatalf("mapped observation differs: %s want %s", mapped, direct)
		}
		if writer, err := Open(f.root, testBinding, f.clock); err == nil {
			writer.Close()
			t.Fatal("visitor ran without the access lock")
		}
		return nil
	})
	if err != nil || visits != 1 {
		t.Fatal(err, visits)
	}
	sentinel := errors.New("visitor refused")
	got := Inspector{}.InspectAccess(context.Background(), f.root, binding, digest, func(inspection.AccessInspection) error { return sentinel })
	want := WithClosedInspection(context.Background(), f.root, testBinding, digest, func(ClosedInspection) error { return sentinel })
	if !errors.Is(got, sentinel) || fmt.Sprintf("%T %v", got, got) != fmt.Sprintf("%T %v", want, want) {
		t.Fatal("visitor error classification changed", got, want)
	}
}

func TestInspectorRefusesExactlyLikeTheStore(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	binding := inspection.AccessBinding{ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID}
	for name, digest := range map[string][32]byte{"zero": {}, "mismatch": {1}} {
		for _, nilVisitor := range []bool{false, true} {
			visit := func(inspection.AccessInspection) error { t.Fatal("refused inspection reached the visitor"); return nil }
			direct := func(ClosedInspection) error { return nil }
			if nilVisitor {
				visit, direct = nil, nil
			}
			got := Inspector{}.InspectAccess(context.Background(), f.root, binding, digest, visit)
			want := WithClosedInspection(context.Background(), f.root, testBinding, digest, direct)
			if got == nil || fmt.Sprintf("%T %v", got, got) != fmt.Sprintf("%T %v", want, want) {
				t.Fatal(name, nilVisitor, got, want)
			}
		}
	}
}

// Distinct values in every field make a swapped field (Revision for
// Generation, OwnerID for ComputerID) visible without a store or native flag.
func TestInspectorMappingCopiesEveryField(t *testing.T) {
	binding := inspection.AccessBinding{ProfileID: "profile-1", OwnerID: "owner-2", ComputerID: "computer-3"}
	if got, want := portJSON(t, repoBinding(binding)), portJSON(t, binding); got != want {
		t.Fatalf("binding mapping changed:\n got %s\nwant %s", got, want)
	}
	var digest [32]byte
	for i := range digest {
		digest[i] = byte(i + 1)
	}
	for _, approval := range []bool{true, false} {
		source := ClosedInspection{Binding: Binding{ProfileID: "profile-4", OwnerID: "owner-5", ComputerID: "computer-6"}, Digest: digest, Status: Status{Revision: 7, Generation: 8, ApprovalPresent: approval}}
		calls, want := 0, errors.New("visitor error")
		err := accessVisitor(func(v inspection.AccessInspection) error {
			calls++
			if got, expected := portJSON(t, v), portJSON(t, source); got != expected {
				t.Fatalf("access mapping changed:\n got %s\nwant %s", got, expected)
			}
			return want
		})(source)
		if err != want || calls != 1 {
			t.Fatal("visitor not called once or error replaced", err, calls)
		}
	}
	if accessVisitor(nil) != nil {
		t.Fatal("nil visitor became non-nil")
	}
}

func portJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
