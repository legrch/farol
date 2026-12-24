package process

import (
	"context"
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// deadlineWithoutNotification models an earlier deadline before cancellation is delivered.
type deadlineWithoutNotification struct{ deadline time.Time }

func (c deadlineWithoutNotification) Deadline() (time.Time, bool) { return c.deadline, true }
func (deadlineWithoutNotification) Done() <-chan struct{}         { return nil }
func (deadlineWithoutNotification) Err() error                    { return nil }
func (deadlineWithoutNotification) Value(any) any                 { return nil }

// No native command is entered. Process/open qualification belongs to Root.
func TestRelaunchDeterministicBoundsAndDrain(t *testing.T) {
	called := false
	fence := func(context.Context) error { called = true; return nil }
	args := []string{"/usr/bin/open", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"}
	if err := Open(context.Background(), time.Now().Add(-time.Second), args, fence); err == nil || called {
		t.Fatal("expired action reached native fence", err)
	}
	for _, size := range []int{0, 4096, 4097} {
		d := &drain{}
		if _, err := d.ReadFrom(strings.NewReader(strings.Repeat("x", size))); err != nil {
			t.Fatal(err)
		}
		if d.complete() != (size <= 4096) {
			t.Fatal("EOF/overflow classification changed", size)
		}
	}

	t.Run("caller_deadline_before_notification", func(t *testing.T) {
		entered := false
		stopBeforeNative := errors.New("fence stops before native dispatch")
		fence := func(context.Context) error { entered = true; return stopBeforeNative }
		ctx := deadlineWithoutNotification{deadline: time.Now().Add(-time.Second)}
		err := Open(ctx, time.Now().Add(time.Minute), args, fence)
		if entered || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired caller deadline was not refused before fence: entered=%t sentinel=%t err=%v", entered, errors.Is(err, stopBeforeNative), err)
		}
	})
}

// The checks around the launch hash the whole installed app. The ten-second cap
// belongs to the open child, so they keep the helper's own bound: a launch that
// is refused because the app was slow to hash leaves the owner without one.
func TestRelaunchChecksKeepTheHelpersBound(t *testing.T) {
	args := []string{"/usr/bin/open", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"}
	until := time.Now().Add(time.Minute)
	stop := errors.New("stop before native launch")
	var deadline time.Time
	err := Open(context.Background(), until, args, func(ctx context.Context) error {
		deadline, _ = ctx.Deadline()
		return stop
	})
	if !errors.Is(err, stop) || !deadline.Equal(until) {
		t.Fatalf("launch check ran under another bound: left=%s err=%v", time.Until(deadline), err)
	}
}

// The child alone has the ten seconds, inside the helper's bound, and both
// checks get exactly that bound. This test binary, running nothing, stands in
// for the child, so no app is ever opened.
func TestRelaunchChildAloneHasTenSeconds(t *testing.T) {
	args := []string{"/usr/bin/open", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"}
	var child time.Time
	previous := start
	t.Cleanup(func() { start = previous })
	start = func(ctx context.Context, cmd *exec.Cmd) error {
		child, _ = ctx.Deadline()
		cmd.Path, cmd.Args = os.Args[0], []string{os.Args[0], "-test.run=^$"}
		return cmd.Start()
	}
	for _, left := range []time.Duration{time.Minute, 5 * time.Second} {
		before := time.Now()
		until := before.Add(left)
		var checks []time.Time
		err := Open(context.Background(), until, args, func(ctx context.Context) error {
			deadline, _ := ctx.Deadline()
			checks = append(checks, deadline)
			return nil
		})
		after := time.Now()
		if err != nil {
			t.Fatal("stand-in child was not accepted", err)
		}
		if len(checks) != 2 || !checks[0].Equal(until) || !checks[1].Equal(until) {
			t.Fatalf("launch checks ran under another bound than %s: %s", until, checks)
		}
		if left > 10*time.Second && (child.Before(before.Add(10*time.Second)) || child.After(after.Add(10*time.Second))) {
			t.Fatalf("open child had %s, not ten seconds", child.Sub(before))
		}
		if left <= 10*time.Second && !child.Equal(until) {
			t.Fatalf("open child outlived the helper's bound: %s past", child.Sub(until))
		}
	}
}

func TestClosedSidecarArgumentsReachTheOriginalFence(t *testing.T) {
	base := []string{"/usr/bin/open", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"}
	sidecar := append(append([]string(nil), base...), "--preview-window-mode=secondary-visible", "--sidecar-display-only")
	stop := errors.New("stop before native launch")
	for _, args := range [][]string{base, sidecar} {
		called := false
		err := Open(context.Background(), time.Now().Add(time.Minute), args, func(context.Context) error { called = true; return stop })
		if !called || !errors.Is(err, stop) {
			t.Fatal("valid closed arguments never reached the fence", args, err)
		}
	}
	for _, suffix := range [][]string{{"--sidecar-display-only"}, {"--sidecar-display-only", "--preview-window-mode=secondary-visible"}, {"--preview-window-mode=secondary-visible", "--allow-primary-display"}, {"--preview-window-mode=secondary-visible", "--sidecar-display-only", "extra"}} {
		args := append(append([]string(nil), base...), suffix...)
		called := false
		if err := Open(context.Background(), time.Now().Add(time.Minute), args, func(context.Context) error { called = true; return stop }); err == nil || called {
			t.Fatal("open suffix escaped its closed grammar", args, err)
		}
	}
}

// Opening a build again asks for a new instance; -n is admitted in that one place.
func TestNewInstanceArgumentsAreClosed(t *testing.T) {
	ordinary := []string{"/usr/bin/open", "-n", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"}
	sidecar := append(append([]string(nil), ordinary...), "--preview-window-mode=secondary-visible", "--sidecar-display-only")
	if !ValidOpenArguments(ordinary) || !ValidOpenArguments(sidecar) || ordinary[1] != "-n" || ordinary[2] != "-a" {
		t.Fatal("the reopening shape was refused or changed", ordinary)
	}
	for _, args := range [][]string{
		{"/usr/bin/open", "-n", "-n", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"},
		{"/usr/bin/open", "-a", "-n", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"},
		{"/usr/bin/open", "-g", "-a", "/never-opened.app", "--args", "--farol-installed-update-relaunch={}"},
		{"/usr/bin/open", "-n"},
	} {
		if ValidOpenArguments(args) {
			t.Fatal("open prefix escaped its closed grammar", args)
		}
	}
}

// One real fixed Open child against an absent bundle in a fresh private namespace.
// Its terminal error and joined EOF do not prove successful application relaunch.
func TestOpenNativeMissingBundle(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled disposable Open failure")
	}
	root, err := os.MkdirTemp("", "farol-open-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("RETAINED Open fixture:", root)
	bundle := filepath.Join(root, "absent-Farol.app")
	if _, err := os.Lstat(bundle); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("fixture bundle is not absent", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	until, _ := ctx.Deadline()
	fences := 0
	err = Open(ctx, until, []string{"/usr/bin/open", "-a", bundle, "--args", "--farol-installed-update-relaunch={}"}, func(context.Context) error { fences++; return nil })
	var failure *release.HelperRecoveryFailure
	if !errors.As(err, &failure) || failure.Code != "launch_failed" || failure.Phase != "refused" || failure.Internal || failure.Uncertain || failure.Cause == nil {
		t.Fatal("original Open child did not return a clean terminal failure", err)
	}
	if fences != 2 {
		t.Fatal("original pre/post fences not joined", fences)
	}
	if _, err := os.Lstat(bundle); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused fixture created an app", err)
	}
}

// The child has already actually exited and its diagnostics are joined when
// this fixture changes the original bound at the second fence. No app exists.
func TestOpenNativeFinalFenceBounds(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled final Open fence")
	}
	for _, kind := range []string{"cancel", "deadline"} {
		t.Run(kind, func(t *testing.T) {
			root, err := os.MkdirTemp("", "farol-open-final-fence-")
			if err != nil {
				t.Fatal(err)
			}
			t.Log("RETAINED Open final-fence fixture:", root)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			until := time.Now().Add(5 * time.Second)
			fences := 0
			err = Open(ctx, until, []string{"/usr/bin/open", "-a", filepath.Join(root, "absent-Farol.app"), "--args", "--farol-installed-update-relaunch={}"}, func(context.Context) error {
				fences++
				if fences == 2 {
					if kind == "cancel" {
						cancel()
					} else {
						time.Sleep(time.Until(until) + time.Millisecond)
					}
				}
				return nil
			})
			want := context.Canceled
			if kind == "deadline" {
				want = context.DeadlineExceeded
			}
			var failure *release.HelperRecoveryFailure
			if fences != 2 || !errors.As(err, &failure) || !failure.Uncertain || !errors.Is(err, want) {
				t.Fatalf("final fence published a stale terminal result: fences=%d err=%v", fences, err)
			}
		})
	}
}
