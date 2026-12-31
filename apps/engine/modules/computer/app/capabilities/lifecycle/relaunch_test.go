//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestAStartWaitsForItsPredecessorBeforeItBegins(t *testing.T) {
	type waited struct{}
	var stays, started error
	before := Predecessor{
		Root: "/computer",
		Await: func(ctx context.Context, root string, patience time.Duration) (context.Context, error) {
			if root != "/computer" || patience != 5*time.Second {
				t.Fatal(root, patience)
			}
			return context.WithValue(ctx, waited{}, true), stays
		},
		HeldBy: func(err error, holder string) error {
			if err == nil {
				return nil
			}
			return fmt.Errorf("%s: %w", holder, err)
		},
	}
	runs := 0
	start := func(ctx context.Context) error {
		runs++
		if ctx.Value(waited{}) == nil {
			t.Fatal("the start lost the bound of the wait")
		}
		return started
	}
	// A launch without a state directory has no lifetime and waits all the same.
	var none *Capability
	begin := func() error { return none.Relaunch(context.Background(), before, false, false, start, nil) }
	if err := begin(); err != nil || runs != 1 {
		t.Fatal(runs, err)
	}
	started = errDisk
	if err := begin(); !errors.Is(err, errDisk) || err.Error() != "another Farol is running with this profile: "+errDisk.Error() {
		t.Fatal(err)
	}
	stays, runs = errDisk, 0
	if err := begin(); !errors.Is(err, errDisk) || runs != 0 {
		t.Fatal("it began beside a predecessor that stays", runs, err)
	}
}
