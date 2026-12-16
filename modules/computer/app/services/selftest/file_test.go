package selftest

import (
	"context"
	"errors"
	"testing"
)

func TestFixtureWriteThenEditEachOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	if out, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run, Edit: true, WriteHash: "hash"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit before the write")
	}
	write, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run})
	if err != nil || write.Generation != 1 || write.Directory == nil || write.Identity != identity || write.Previous != nil {
		t.Fatal("write refused", err)
	}
	write.End()
	if again, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write retried")
	}
	custody := custodyDouble{"file", new([]string)}
	if _, err := h.v.KeepFile(context.Background(), KeepFileCommand{Run: run, Custody: custody, File: identity, Hash: "hash", Operation: "write", Write: true}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run, Edit: true, WriteHash: "other"}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit of another write")
	}
	edit, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run, Edit: true, WriteHash: "hash"})
	if err != nil || edit.Previous != custody || edit.File != identity {
		t.Fatal("edit refused", err)
	}
	if _, err := h.v.DropFileCustody(context.Background(), DropFileCustodyCommand{Run: run}); err != nil || RunFixtureOf(run).FixtureCustody != nil {
		t.Fatal("previous custody kept", err)
	}
	edit.End()
	if again, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run, Edit: true, WriteHash: "hash"}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit retried")
	}
}

func TestFixtureFileRequiresTheRunsSettledCreation(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	if out, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write without a scratch")
	}
	h = newHarness(t, context.Background())
	run = h.created(t, custodyDouble{"directory", new([]string)})
	h.l.records[other] = &recordDouble{pending: true}
	if out, err := h.v.BeginFile(context.Background(), BeginFileCommand{Run: run}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write beside an unsettled record")
	}
}
