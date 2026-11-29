package admission

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

type owner struct {
	current *port.CurrentBinding
	err     error
	calls   int // callback invocations
	repeat  bool
}

func (o *owner) WithCurrent(_ context.Context, f func(*port.CurrentBinding) error) error {
	err := f(o.current)
	if o.repeat {
		_ = f(o.current)
	}
	if o.err != nil {
		return o.err
	}
	return err
}

func selected() port.CurrentBinding {
	return port.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}
}

func TestNewRefusesMissingOwnerAndInvalidSelection(t *testing.T) {
	if _, err := New(nil, selected()); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	bad := selected()
	bad.TaskEpoch = 0
	if _, err := New(&owner{}, bad); !errors.Is(err, task.ErrInvalid) {
		t.Fatal(err)
	}
	if c, err := New(&owner{}, selected()); err != nil || c == nil {
		t.Fatal(c, err)
	}
}

func TestWithCurrentDeliversACopyOfTheExactSelection(t *testing.T) {
	cur := selected()
	c, _ := New(&owner{current: &cur}, selected())
	var seen *port.CurrentBinding
	if err := c.WithCurrent(context.Background(), func(b *port.CurrentBinding) error { seen = b; b.TurnID = "mutated"; return nil }); err != nil || seen == nil {
		t.Fatal(seen, err)
	}
	if cur.TurnID != "turn" {
		t.Fatal("callback mutated the owner's binding")
	}
}

func TestWithCurrentNoAdmissionIsNilAndForeignBindingIsIdentity(t *testing.T) {
	c, _ := New(&owner{}, selected())
	called := false
	if err := c.WithCurrent(context.Background(), func(b *port.CurrentBinding) error { called = b == nil; return nil }); err != nil || !called {
		t.Fatal(called, err)
	}
	other := selected()
	other.TurnID = "other"
	c, _ = New(&owner{current: &other}, selected())
	if err := c.WithCurrent(context.Background(), func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
}

func TestWithCurrentPreservesCallbackRefusalAndHidesOwnerFailure(t *testing.T) {
	cur := selected()
	refusal := task.ErrState
	c, _ := New(&owner{current: &cur, err: refusal}, selected())
	if err := c.WithCurrent(context.Background(), func(*port.CurrentBinding) error { return refusal }); !errors.Is(err, refusal) {
		t.Fatal(err)
	}
	c, _ = New(&owner{current: &cur, err: errors.New("native diagnostic")}, selected())
	if err := c.WithCurrent(context.Background(), func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestWithCurrentRefusesNilInspectCancelledAndRepeatedCallback(t *testing.T) {
	cur := selected()
	c, _ := New(&owner{current: &cur}, selected())
	if err := c.WithCurrent(context.Background(), nil); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	var nilController *Controller
	if err := nilController.WithCurrent(context.Background(), func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.WithCurrent(ctx, func(*port.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	c, _ = New(&owner{current: &cur, repeat: true}, selected())
	if err := c.WithCurrent(context.Background(), func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("repeated owner callback accepted", err)
	}
}
