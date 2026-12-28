package selftest

import (
	"context"
	"errors"
	"testing"
)

func TestFixtureWriteThenEditEachOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	if out, err := h.v.beginFile(context.Background(), run, true, "hash"); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit before the write")
	}
	write, err := h.v.beginFile(context.Background(), run, false, "")
	if err != nil || write.generation != 1 || write.directory == nil || write.identity != identity || write.previous != nil {
		t.Fatal("write refused", err)
	}
	write.End()
	if again, err := h.v.beginFile(context.Background(), run, false, ""); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write retried")
	}
	custody := custodyDouble{"file", new([]string)}
	if err := h.v.keepFile(run, keptFile{custody: custody, file: identity, hash: "hash", operation: "write", write: true}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.v.beginFile(context.Background(), run, true, "other"); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit of another write")
	}
	edit, err := h.v.beginFile(context.Background(), run, true, "hash")
	if err != nil || edit.previous != custody || edit.file != identity {
		t.Fatal("edit refused", err)
	}
	if err := h.v.dropFileCustody(run); err != nil || RunFixtureOf(run).FixtureCustody != nil {
		t.Fatal("previous custody kept", err)
	}
	edit.End()
	if again, err := h.v.beginFile(context.Background(), run, true, "hash"); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("edit retried")
	}
}

func TestFixtureFileRequiresTheRunsSettledCreation(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	if out, err := h.v.beginFile(context.Background(), run, false, ""); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write without a scratch")
	}
	h = newHarness(t, context.Background())
	run = h.created(t, custodyDouble{"directory", new([]string)})
	h.l.records[other] = &recordDouble{pending: true}
	if out, err := h.v.beginFile(context.Background(), run, false, ""); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("write beside an unsettled record")
	}
}
