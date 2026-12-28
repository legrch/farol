package selftest

import (
	"context"
	"errors"
	"testing"
)

func TestFixtureReadBorrowsOnlyTheEditedFile(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	if out, _, err := h.v.beginRead(context.Background(), run, "after"); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read before the edit")
	}
	file := custodyDouble{"file", new([]string)}
	EditRun(run, func(f *RunFixture) {
		f.FixtureCustody, f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation, f.FixtureEditStarted = file, identity, "after", "edit", true
	})
	if out, _, err := h.v.beginRead(context.Background(), run, "other"); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read of another edit")
	}
	read, binding, err := h.v.beginRead(context.Background(), run, "after")
	if err != nil || binding.RunID != original || binding.File != identity || binding.FileHold != file || binding.DirectoryHold == nil {
		t.Fatal("read refused", err)
	}
	if again, _, err := h.v.beginRead(context.Background(), run, "after"); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read inside an active call")
	}
	read.End()
	EditRun(run, func(f *RunFixture) { f.FixtureOperation = "" })
	if out, _, err := h.v.beginRead(context.Background(), run, "after"); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read of an edit without a valid operation")
	}
}
