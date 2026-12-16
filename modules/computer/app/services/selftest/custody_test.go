package selftest

import (
	"context"
	"testing"
)

func TestCloseCustodyClosesTheFileFirstOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	if _, err := h.v.CloseCustody(context.Background(), CloseCustodyCommand{}); err != nil {
		t.Fatal("no run", err)
	}
	run := h.begin(t)
	var log []string
	EditRun(run, func(f *RunFixture) {
		f.ScratchCustody, f.FixtureCustody = custodyDouble{"directory", &log}, custodyDouble{"file", &log}
	})
	if _, err := h.v.CloseCustody(context.Background(), CloseCustodyCommand{}); err != nil || len(log) != 2 || log[0] != "file" || log[1] != "directory" {
		t.Fatal("custody order", log, err)
	}
	if _, err := h.v.CloseCustody(context.Background(), CloseCustodyCommand{}); err != nil || len(log) != 2 {
		t.Fatal("custody closed twice", log)
	}
}
