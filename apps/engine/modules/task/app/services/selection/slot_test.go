package selection

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAHostReadOpensASlotOnlyWhereItCanBeSealed(t *testing.T) {
	f := newFenceFixture()
	var absent *HostRead
	for name, read := range map[string]*HostRead{"absent": absent, "other host": {HostID: "other", Reader: f}, "no reader": {HostID: "codex"}} {
		if slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner}); slot != nil {
			t.Fatal(name, slot)
		}
	}
	read := &HostRead{HostID: "codex", Reader: f}
	slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner})
	want := f.published
	want.Binding.HostID = "codex"
	f.published.Reference.TurnID = "later"
	if slot == nil || slot.Published() != want {
		t.Fatal("not sealed to the publication of its opening", slot)
	}
	f.ownerErr = task.ErrUnavailable
	if slot := read.Open(context.Background(), SlotDependencies{Owner: f.owner}); slot != nil {
		t.Fatal("unpublished", slot)
	}
}

func TestOneLeaseNarrowsOneRead(t *testing.T) {
	f := newFenceFixture()
	deadline := time.Now().Add(time.Hour)
	var refused error
	var bounded []time.Time
	ended := 0
	slot := (&HostRead{HostID: "codex", Reader: f}).Open(context.Background(), SlotDependencies{Owner: f.owner,
		Lease: func(context.Context) (time.Time, func(context.Context) error, error) {
			f.calls = append(f.calls, "lease")
			return deadline, func(context.Context) error { f.calls = append(f.calls, "current"); return f.leaseErr }, refused
		},
		WithDeadline: func(ctx context.Context, at time.Time) (context.Context, context.CancelFunc) {
			bounded = append(bounded, at)
			return ctx, func() { ended++ }
		}})
	f.calls = nil
	out, err := slot.Read(context.Background(), ReadQuery{})
	if err != nil || out.Thread != *f.answer || !slices.Equal(f.calls, []string{"lease", "owner", "current", "read", "owner", "current"}) || !slices.Equal(bounded, []time.Time{deadline}) || ended != 1 {
		t.Fatal(out, err, f.calls, bounded, ended)
	}
	f.answer = nil
	if out, err := slot.Read(context.Background(), ReadQuery{}); out != nil || err != task.ErrUnknown {
		t.Fatal(out, err)
	}
	// Whatever a lease fails with, nothing was read.
	f.calls, refused = nil, errors.Join(task.ErrUnknown, errors.New("private"))
	if out, err := slot.Read(context.Background(), ReadQuery{}); out != nil || err != task.ErrUnavailable || !slices.Equal(f.calls, []string{"lease"}) {
		t.Fatal(out, err, f.calls)
	}
}
