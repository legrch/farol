package selftest

import (
	"context"
	"errors"
	"testing"
)

func TestFixtureReadBorrowsOnlyTheEditedFile(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	if out, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "after"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read before the edit")
	}
	file := custodyDouble{"file", new([]string)}
	EditRun(run, func(f *RunFixture) {
		f.FixtureCustody, f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation, f.FixtureEditStarted = file, identity, "after", "edit", true
	})
	if out, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "other"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read of another edit")
	}
	read, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "after"})
	if err != nil || read.Binding.RunID != original || read.Binding.File != identity || read.Binding.FileHold != file || read.Binding.DirectoryHold == nil {
		t.Fatal("read refused", err)
	}
	if again, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "after"}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read inside an active call")
	}
	read.End()
	EditRun(run, func(f *RunFixture) { f.FixtureOperation = "" })
	if out, err := h.v.BeginRead(context.Background(), BeginReadCommand{Run: run, EditHash: "after"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("read of an edit without a valid operation")
	}
}
