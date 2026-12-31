package lease

import (
	"os"
	"path/filepath"
	"testing"

	promotion "github.com/legrch/farol/pkg/lease"
)

// An edit and an update exclude each other over the one file, whichever side
// holds it first.
func TestAdmissionAndPromotionExcludeEachOther(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	admission, err := NewAdmission(directory, "build")
	if err != nil {
		t.Fatal(err)
	}
	promotion, err := promotion.New(directory, "next-build", "promotion")
	if err != nil {
		t.Fatal(err)
	}

	edit, err := admission.Acquire(t.Context())
	if err != nil || edit == nil || !edit.Verify(t.Context()) {
		t.Fatalf("the edit: %v %v", edit, err)
	}
	if update, busy, err := promotion.Acquire(t.Context()); update != nil || !busy {
		t.Fatalf("an update beside an edit: %v %v", update, err)
	}
	edit.Release(t.Context())

	update, _, err := promotion.Acquire(t.Context())
	if err != nil || update == nil {
		t.Fatal(err)
	}
	if beside, err := admission.Acquire(t.Context()); beside != nil || err != nil {
		t.Fatalf("an edit beside an update: %v %v", beside, err)
	}
	if err := update.Release(); err != nil {
		t.Fatal(err)
	}

	// A lease file replaced by hand no longer verifies.
	held, _ := admission.Acquire(t.Context())
	if err := os.Remove(filepath.Join(directory, "promotion.lease")); err != nil {
		t.Fatal(err)
	}
	if held.Verify(t.Context()) {
		t.Fatal("a removed lease verifies")
	}
}
