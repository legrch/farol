package policy

import (
	"context"
	"testing"
)

func TestReadDistinguishesAbsenceFromAnInvalidSnapshot(t *testing.T) {
	ctx := context.Background()
	d := &decoder{}
	c := New(Deps{Decoder: d})
	if p, err := c.FindPolicy(ctx, nil); err != nil || p != nil {
		t.Fatal(p, err)
	}
	d.p = fixture()
	if p, err := c.FindPolicy(ctx, nil); err != nil || p == nil {
		t.Fatal(p, err)
	}
	d.p.DefaultHarness = "absent"
	if p, err := c.FindPolicy(ctx, nil); err == nil || p != nil {
		t.Fatal(p, err)
	}
	if d.requestCalls != 0 {
		t.Fatal("read selected a model")
	}
}
