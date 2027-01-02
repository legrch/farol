package claude

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func TestWithdrawMatchesAllFields(t *testing.T) {
	r := fixture(t)
	old := launch()
	must(t, r.PublishLaunch(t.Context(), old))
	for i := range 4 {
		different := old
		switch i {
		case 0:
			different.File = "/elsewhere/computer-go-launch.json"
		case 1:
			different.SHA256 = strings.Repeat("3", 64)
		case 2:
			different.RuntimeID = "another"
		case 3:
			different.Generation++
		}
		must(t, r.WithdrawLaunch(t.Context(), different))
		expect(t, r, &old)
	}
	must(t, r.WithdrawLaunch(t.Context(), old))
	expect(t, r, nil)
	must(t, r.WithdrawLaunch(t.Context(), old))
}

func TestSuccessorKeepsItsLaunch(t *testing.T) {
	for _, order := range []string{"publish first", "withdraw first"} {
		t.Run(order, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := fixture(t)
				second, err := New(filepath.Dir(first.directory))
				must(t, err)
				old := launch()
				next := old
				next.Generation++
				must(t, first.PublishLaunch(t.Context(), old))

				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				start := func() error { return first.PublishLaunch(ctx, next) }
				compete := func() error { return second.WithdrawLaunch(ctx, old) }
				if order == "withdraw first" {
					start = func() error { return first.WithdrawLaunch(ctx, old) }
					compete = func() error { return second.PublishLaunch(ctx, next) }
				}

				// Start the other writer at the first sync, before the rename
				// or just after removal. It must block until the lock is released.
				done := make(chan error, 1)
				first.sync = func(fd int) error {
					first.sync = unix.Fsync
					go func() { done <- compete() }()
					synctest.Wait()
					if len(done) != 0 {
						t.Error("second writer bypassed the lock")
					}
					return unix.Fsync(fd)
				}
				must(t, start())
				must(t, <-done)
				expect(t, first, &next)
			})
		})
	}
}

func TestCancellationWhileLocked(t *testing.T) {
	r := fixture(t)
	must(t, r.PublishLaunch(t.Context(), launch()))
	r.sync = func(fd int) error {
		other, err := New(filepath.Dir(r.directory))
		must(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		refused(t, other.WithdrawLaunch(ctx, launch()))
		if ctx.Err() == nil {
			t.Fatal("withdraw did not wait for the context")
		}
		return unix.EIO
	}
	refused(t, r.PublishLaunch(t.Context(), launch()))
	expect(t, r, new(launch()))
}
