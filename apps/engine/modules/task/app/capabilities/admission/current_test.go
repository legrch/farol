package admission

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestWithCurrentDeliversACopyOfTheExactSelection(t *testing.T) {
	cur := selected()
	c, _ := New(&owner{current: &cur}, selected())
	var seen *task.CurrentBinding
	if err := c.WithCurrent(context.Background(), func(b *task.CurrentBinding) error { seen = b; b.TurnID = "mutated"; return nil }); err != nil || seen == nil {
		t.Fatal(seen, err)
	}
	if cur.TurnID != "turn" {
		t.Fatal("callback mutated the owner's binding")
	}
}

func TestWithCurrentNoAdmissionIsNilAndForeignBindingIsIdentity(t *testing.T) {
	c, _ := New(&owner{}, selected())
	called := false
	if err := c.WithCurrent(context.Background(), func(b *task.CurrentBinding) error { called = b == nil; return nil }); err != nil || !called {
		t.Fatal(called, err)
	}
	other := selected()
	other.TurnID = "other"
	c, _ = New(&owner{current: &other}, selected())
	if err := c.WithCurrent(context.Background(), func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
}

func TestWithCurrentPreservesCallbackRefusalAndHidesOwnerFailure(t *testing.T) {
	cur := selected()
	refusal := task.ErrState
	c, _ := New(&owner{current: &cur, err: refusal}, selected())
	if err := c.WithCurrent(context.Background(), func(*task.CurrentBinding) error { return refusal }); !errors.Is(err, refusal) {
		t.Fatal(err)
	}
	c, _ = New(&owner{current: &cur, err: errors.New("native diagnostic")}, selected())
	if err := c.WithCurrent(context.Background(), func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestWithCurrentRefusesNilInspectCancelledAndRepeatedCallback(t *testing.T) {
	cur := selected()
	c, _ := New(&owner{current: &cur}, selected())
	if err := c.WithCurrent(context.Background(), nil); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	var nilController *Capability
	if err := nilController.WithCurrent(context.Background(), func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.WithCurrent(ctx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	c, _ = New(&owner{current: &cur, repeat: true}, selected())
	if err := c.WithCurrent(context.Background(), func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("repeated owner callback accepted", err)
	}
}
