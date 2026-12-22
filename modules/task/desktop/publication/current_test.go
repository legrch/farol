package publication

import (
	"context"
	"testing"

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
