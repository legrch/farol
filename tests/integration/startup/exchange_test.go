//go:build darwin || linux

package startup_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"golang.org/x/sys/unix"
)

func exchangeDir(t *testing.T, path string) lock.Directory {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	var st unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	return lock.Directory{File: f, Identity: lock.Identity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(st.Ino, 10)}}
}

// Synthetic helper and abrupt initiator use only disposable test state.
func TestReleaseExchange(t *testing.T) {
	mode := os.Getenv("FAROL_EXCHANGE_MODE")
	if mode == "helper" {
		input, channels, held, err := (updater.OwnedCustody{}).TakeClosed()
		if err != nil {
			os.Exit(31)
		}
		// Match the helper's real borrow span, including the wait for
		// permission to continue. A previous empty borrow permitted fd5
		// to be finalized before the parent probed the lock.
		if held.Borrow(func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			req, err := input.Read(ctx, time.Now().Add(8*time.Second))
			if err != nil || string(req) != "request" {
				os.Exit(33)
			}
			if channels.Emit(ctx, time.Now().Add(8*time.Second), []byte("ack")) != nil {
				os.Exit(34)
			}
			cont, err := channels.AwaitContinue(ctx, time.Now().Add(8*time.Second))
			want := os.Getenv("FAROL_EXCHANGE_CASE")
			if want == "before" {
				var reason *channel.Failure
				if !errors.As(err, &reason) || reason.Code != "helper_channels_continue_empty" || reason.Uncertain || reason.CleanupUnconfirmed || ctx.Err() != nil || len(cont) != 0 {
					os.Exit(35)
				}
			} else if err != nil || string(cont) != "continue" {
				os.Exit(36)
			}
			runtime.GC()
			if publishDrainFile(os.Getenv("FAROL_EXCHANGE_RESULT"), want) != nil {
				os.Exit(37)
			}
			if waitDrainFile(os.Getenv("FAROL_EXCHANGE_RELEASE")) != nil {
				os.Exit(38)
			}
			return errors.Join(input.Close(), channels.Close())
		}) != nil {
			os.Exit(32)
		}
		// Finishing the callback does not close the process-owned leases.
		// Leave the test-only writer open until the kernel closes it on exit.
		if n, err := unix.Write(10, []byte("X")); err != nil || n != 1 {
			os.Exit(39)
		}
		os.Exit(0)
	}
	if mode == "initiator" {
		lifetime := os.NewFile(3, "exchange-helper-lifetime")
		if lifetime == nil {
			t.Fatal("missing lifetime pipe")
		}
		defer lifetime.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		state, profile, slotPath := os.Getenv("FAROL_EXCHANGE_STATE"), os.Getenv("FAROL_EXCHANGE_PROFILE"), os.Getenv("FAROL_EXCHANGE_SLOT")
		drain, err := container.ReleaseDrain(ctx, state, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		access, err := os.OpenFile(filepath.Join(profile, "access"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err = unix.Flock(int(access.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(time.Minute)
		promotion, err := lock.AcquirePromotion(ctx, exchangeDir(t, profile), until)
		if err != nil {
			t.Fatal(err)
		}
		slot, err := lock.AcquireSlot(ctx, exchangeDir(t, slotPath), until)
		if err != nil {
			t.Fatal(err)
		}
		var expected release.HelperIdentity
		if err = promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error { expected = release.HelperIdentity(id); return nil }); err != nil {
			t.Fatal(err)
		}
		// Kill only this reexecuted initiator. The parent checks the exact
		// signal and the helper independently reports what it received.
		stop := func() {
			if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
				t.Fatal(err)
			}
			<-ctx.Done() // Darwin may return from kill before delivering it.
			os.Exit(40)
		}
		starts := 0
		sender := updater.OwnedSender{Promotion: promotion, Slot: slot, Start: func(_ context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
			starts++
			if err := os.WriteFile(os.Getenv("FAROL_EXCHANGE_START"), []byte(strconv.Itoa(starts)), 0600); err != nil {
				return release.HelperSelfIdentity{}, err
			}
			if starts != 1 {
				return release.HelperSelfIdentity{}, errors.New("repeat")
			}
			dup, err := drain.Duplicate()
			if err != nil {
				return release.HelperSelfIdentity{}, err
			}
			defer dup.Close()
			files[4], files[5] = access, dup
			cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseExchange$")
			cmd.Env = append(os.Environ(), "FAROL_EXCHANGE_MODE=helper")
			// The updater owns 3-9. Only this fixture inherits fd10.
			if len(files) != 7 {
				t.Fatal("unexpected updater descriptors")
			}
			cmd.ExtraFiles = append(files[:len(files):len(files)], lifetime)
			cmd.Stderr = nil
			if err = cmd.Start(); err != nil {
				return release.HelperSelfIdentity{}, err
			}
			return release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture"}, nil
		}}
		err = sender.Exchange(ctx, []byte("request"), expected, release.Build{}, func(context.Context) error { return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(_ context.Context, _ release.HelperSelfIdentity, ack []byte) ([]byte, error) {
			if string(ack) != "ack" {
				return nil, errors.New("bad ack")
			}
			if os.Getenv("FAROL_EXCHANGE_CASE") == "before" {
				stop()
			}
			return []byte("continue"), nil
		})
		if err != nil || starts != 1 {
			t.Fatalf("exchange: %v starts=%d", err, starts)
		}
		if sender.Exchange(ctx, []byte("request"), expected, release.Build{}, func(context.Context) error { return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) { return nil, nil }) == nil || starts != 1 {
			t.Fatal("repeated exchange")
		}
		stop()
	}
	for _, scenario := range []string{"before", "after"} {
		t.Run(scenario, func(t *testing.T) {
			state, marker := releaseDrainFixture(t)
			profile, slot := t.TempDir(), t.TempDir()
			if err := errors.Join(os.Chmod(profile, 0700), os.Chmod(slot, 0700)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profile, "promotion.lease"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			result, gate := filepath.Join(state, "result"), filepath.Join(state, "gate")
			exitRead, exitWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			// The initiator is killed and cannot Wait for its child. A status
			// byte followed by EOF distinguishes completion from actual exit,
			// including under -race where os.Exit may spend time in teardown.
			waitExit := func() error {
				if err := exitRead.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
					return err
				}
				data, err := io.ReadAll(io.LimitReader(exitRead, 2))
				if err != nil {
					return err
				}
				if string(data) != "X" {
					return errors.New("missing or duplicate helper completion")
				}
				return nil
			}
			waited := false
			t.Cleanup(func() {
				if !waited {
					_ = os.WriteFile(gate, []byte("release"), 0600)
					_ = waitExit()
				}
				_ = exitRead.Close()
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReleaseExchange$")
			cmd.Env = append(os.Environ(), "FAROL_EXCHANGE_MODE=initiator", "FAROL_EXCHANGE_CASE="+scenario, "FAROL_EXCHANGE_STATE="+state, "FAROL_EXCHANGE_PROFILE="+profile, "FAROL_EXCHANGE_SLOT="+slot, "FAROL_EXCHANGE_RESULT="+result, "FAROL_EXCHANGE_RELEASE="+gate, "FAROL_EXCHANGE_START="+filepath.Join(state, "starts"))
			cmd.ExtraFiles = []*os.File{exitWrite}
			out, err := cmd.CombinedOutput()
			if closeErr := exitWrite.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || ctx.Err() != nil {
				t.Fatalf("initiator: %v %s", err, out)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("unexpected initiator exit: %v %s", err, out)
			}
			expectDrainReceipt(t, result, scenario)
			expectDrainReceipt(t, filepath.Join(state, "starts"), "1")
			before, err := os.Stat(marker)
			if err != nil {
				t.Fatal(err)
			}
			paths := []string{filepath.Join(profile, "promotion.lease"), slot, filepath.Join(profile, "access"), filepath.Join(state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle", "lifetime.lock")}
			check := func(blocked bool) {
				t.Helper()
				for _, path := range paths {
					f, err := os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					deadline := time.Now().Add(time.Second)
					for {
						err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
						if blocked || err == nil || time.Now().After(deadline) {
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
					_ = f.Close()
					if blocked && !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) || !blocked && err != nil {
						t.Fatalf("lock %s blocked=%v: %v", path, blocked, err)
					}
				}
			}
			check(true)
			if d, e := container.ReleaseDrain(context.Background(), state, func() error { return nil }); e == nil {
				_ = d.Close()
				t.Fatal("admitted while helper holds lifetime")
			}
			if err = publishDrainFile(gate, "release"); err != nil {
				t.Fatal(err)
			}
			waited = true
			if err := waitExit(); err != nil {
				t.Fatalf("helper exit: %v", err)
			}
			check(false)
			if d, e := container.ReleaseDrain(context.Background(), state, func() error { return nil }); e == nil {
				_ = d.Close()
				t.Fatal("admitted stale marker")
			}
			after, err := os.Stat(marker)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("marker changed", err)
			}
		})
	}
}
