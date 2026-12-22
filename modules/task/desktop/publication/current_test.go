package publication

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestRequestedNeedsALiveCallerAndAValidRoute(t *testing.T) {
	ctx := context.Background()
	if err := Requested(ctx, "host", "/private/scratch"); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, err := range map[string]error{
		"context":   Requested(nil, "host", "/private/scratch"),
		"cancelled": Requested(cancelled, "host", "/private/scratch"),
		"host":      Requested(ctx, "", "/private/scratch"),
		"scratch":   Requested(ctx, "host", "/"),
	} {
		if err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

func TestReadableRefusesInDoubtWithdrawnAndSupersededVisits(t *testing.T) {
	current := Visit{Published: true, Selected: true, Fence: "18446744073709551615", Revision: 18446744073709551615}
	if err := Readable(current); err != nil {
		t.Fatal(err)
	}
	// In doubt outranks every other fact.
	if err := Readable(Visit{Unknown: true, Exhausted: true}); err != task.ErrUnknown {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Visit){
		"exhausted":   func(v *Visit) { v.Exhausted = true },
		"unpublished": func(v *Visit) { v.Published = false },
		"unselected":  func(v *Visit) { v.Selected = false },
		"superseded":  func(v *Visit) { v.Revision-- },
		"padded":      func(v *Visit) { v.Fence = "01"; v.Revision = 1 },
		"revision":    func(v *Visit) { v.Fence, v.Revision = "0", 0 },
	} {
		v := current
		change(&v)
		if err := Readable(v); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

// routedSnapshot records the route a successful read binds.
type routedSnapshot struct{ model, host, scratch string }

func (s routedSnapshot) WithRoute(hostID, scratch string) routedSnapshot {
	s.host, s.scratch = hostID, scratch
	return s
}

func TestCurrentCopiesBothProjectionsOfOneVisit(t *testing.T) {
	ctx := context.Background()
	held := &routedSnapshot{model: "published"}
	pair := &wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}
	fence := Visit{Published: true, Fence: "3", Revision: 3}
	visits := 0
	// A second visit would find a republication, which must never be mixed in.
	visit := func(inspect func(Found[routedSnapshot]) error) error {
		visits++
		if visits != 1 {
			return inspect(Found[routedSnapshot]{Visit: fence, Snapshot: &routedSnapshot{model: "republished"}})
		}
		return inspect(Found[routedSnapshot]{Visit: fence, Snapshot: held, Read: pair})
	}
	got, read, err := Current(ctx, true, "host", "/private/scratch", visit)
	if err != nil || visits != 1 || got != (routedSnapshot{"published", "host", "/private/scratch"}) || read == nil || read == pair || *read != *pair || *held != (routedSnapshot{model: "published"}) {
		t.Fatal(got, read, err, visits, *held)
	}
	visits = 0
	if _, read, err := Current(ctx, true, "host", "/private/scratch", func(inspect func(Found[routedSnapshot]) error) error {
		return inspect(Found[routedSnapshot]{Visit: fence, Snapshot: held})
	}); err != nil || read != nil {
		t.Fatal("absent pair was invented", read, err)
	}
}

func TestCurrentRefusesBeforeAndDuringTheVisit(t *testing.T) {
	ctx := context.Background()
	held := &routedSnapshot{model: "published"}
	pair := &wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}
	current := Found[routedSnapshot]{Visit: Visit{Published: true, Fence: "3", Revision: 3}, Snapshot: held, Read: pair}
	visits := 0
	reading := func(found Found[routedSnapshot]) func(func(Found[routedSnapshot]) error) error {
		return func(inspect func(Found[routedSnapshot]) error) error { visits++; return inspect(found) }
	}
	refused := func(want error, owned bool, ctx context.Context, scratch string, visit func(func(Found[routedSnapshot]) error) error) {
		t.Helper()
		got, read, err := Current(ctx, owned, "host", scratch, visit)
		if got != (routedSnapshot{}) || read != nil || err != want {
			t.Fatal(got, read, err, "want", want)
		}
	}
	refused(task.ErrUnavailable, false, ctx, "/private/scratch", reading(current))
	refused(task.ErrUnavailable, true, nil, "/private/scratch", reading(current))
	refused(task.ErrUnavailable, true, ctx, "/", reading(current))
	if visits != 0 {
		t.Fatal("a refused caller visited the publication", visits)
	}
	// A selection the publication does not carry is derived, never supplied.
	unselected := current
	unselected.Selected, unselected.Snapshot = true, nil
	refused(task.ErrUnavailable, true, ctx, "/private/scratch", reading(unselected))
	unknown := current
	unknown.Unknown = true
	refused(task.ErrUnknown, true, ctx, "/private/scratch", reading(unknown))
	exhausted := current
	exhausted.Exhausted = true
	refused(task.ErrUnavailable, true, ctx, "/private/scratch", reading(exhausted))
	// The owner's own failure reaches the caller and publishes nothing, even after
	// an accepted inspection.
	failed := errors.New("controlled visit failure")
	refused(failed, true, ctx, "/private/scratch", func(inspect func(Found[routedSnapshot]) error) error {
		if err := inspect(current); err != nil {
			return err
		}
		return failed
	})
}
