//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"time"
)

type waited struct{}
type prior struct {
	t     *testing.T
	stays error
}

func (p *prior) AwaitStore(ctx context.Context, patience time.Duration) (context.Context, error) {
	if patience != 5*time.Second {
		p.t.Fatal(patience)
	}
	return context.WithValue(ctx, waited{}, true), p.stays
}

func (*prior) IsStoreHeld(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK)
}

func TestAStartWaitsForItsPredecessorBeforeItBegins(t *testing.T) {
	before := &prior{t: t}
	var started error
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
	begin := func() error {
		return none.Relaunch(context.Background(), before, false, false, start, nil)
	}
	if err := begin(); err != nil || runs != 1 {
		t.Fatal(runs, err)
	}
	started = errDisk
	if err := begin(); err != errDisk {
		t.Fatal("unrelated error renamed", err)
	}
	started = syscall.EWOULDBLOCK
	if err := begin(); !errors.Is(err, syscall.EWOULDBLOCK) || err.Error() != "another Farol is running with this profile: "+syscall.EWOULDBLOCK.Error() {
		t.Fatal(err)
	}
	before.stays, runs = syscall.EWOULDBLOCK, 0
	if err := begin(); !errors.Is(err, syscall.EWOULDBLOCK) || runs != 0 {
		t.Fatal("it began beside a predecessor that stays", runs, err)
	}
}
