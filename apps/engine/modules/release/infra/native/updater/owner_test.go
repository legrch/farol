package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
)

func TestTransferredAdmissionNeverFallsBack(t *testing.T) {
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	directory := lock.Directory{File: parent, Identity: lock.Identity(identity)}
	ctx, until := t.Context(), time.Now().Add(time.Minute)
	verify := func(context.Context) error { return nil }
	take := func(a *closedAdmission, f *os.File) error {
		return takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, verify, f)
	}
	rejected := &closedAdmission{}
	if err := take(rejected, parent); err == nil || rejected.slotOwner != nil {
		t.Fatal("acquired instead of inheriting")
	}
	original, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	accepted := &closedAdmission{}
	if err = original.StartWithSlot(ctx, func(f *os.File, _ lock.Identity) error {
		if take(rejected, f) == nil {
			t.Fatal("retried refused inheritance")
		}
		return take(accepted, f)
	}); err != nil {
		t.Fatal(err)
	}
	if err = original.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := lock.AcquireSlot(ctx, directory, until); err == nil || other != nil {
		t.Fatal("lost custody after sender closed")
	}
	if err = accepted.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestOwnedSender uses a disposable reexecuted test process, not an installed helper.
// Its request and continuation reads require EOF, and it keeps both inherited
// descriptions until the parent has checked exclusion after closing its owners.
func TestOwnedSender(t *testing.T) {
	const flag = "FAROL_TEST_OWNED_SENDER_CHILD"
	if mode := os.Getenv(flag); mode != "" {
		input, channels, held, err := (OwnedCustody{}).TakeClosed()
		if err != nil {
			os.Exit(81)
		}
		defer input.Close()
		defer channels.Close()
		if err = held.Borrow(func() error { return nil }); err != nil {
			os.Exit(82)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		request, err := input.Read(ctx, time.Now().Add(8*time.Second))
		if mode == "before" {
			if err == nil || len(request) != 0 {
				os.Exit(83)
			}
		} else {
			if err != nil || string(request) != "request" {
				os.Exit(84)
			}
			ack := []byte("ack")
			if mode == "bad" {
				ack = []byte("bad")
			}
			if err = channels.Emit(ctx, time.Now().Add(8*time.Second), ack); err != nil {
				os.Exit(85)
			}
			continuation, err := channels.AwaitContinue(ctx, time.Now().Add(8*time.Second))
			if mode == "bad" {
				if err == nil || len(continuation) != 0 {
					os.Exit(86)
				}
			} else if err != nil || string(continuation) != "continue" {
				os.Exit(87)
			}
		}
		if _, err = os.Stdout.Write([]byte{1}); err != nil {
			os.Exit(88)
		}
		var release [1]byte
		if _, err = io.ReadFull(os.Stdin, release[:]); err != nil || release[0] != 1 {
			os.Exit(89)
		}
		os.Exit(0)
	}
	for _, mode := range []string{"ok", "before", "bad", "wrong-lease"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			until := time.Now().Add(time.Minute)
			profilePath, slotPath := t.TempDir(), t.TempDir()
			if err := os.Chmod(profilePath, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(slotPath, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profilePath, "promotion.lease"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			profile, pi := borrowedState(t, profilePath)
			slotDir, si := borrowedState(t, slotPath)
			pdir := lock.Directory{File: profile, Identity: lock.Identity(pi)}
			sdir := lock.Directory{File: slotDir, Identity: lock.Identity(si)}
			promotion, err := lock.AcquirePromotion(ctx, pdir, until)
			if err != nil {
				t.Fatal(err)
			}
			defer promotion.Close()
			slot, err := lock.AcquireSlot(ctx, sdir, until)
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			var expected release.HelperIdentity
			if err = promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
				expected = release.HelperIdentity{Device: id.Device, Inode: id.Inode}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "wrong-lease" {
				expected.Inode = "0"
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnedSender$")
			cmd.Env = append(os.Environ(), flag+"="+mode)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			cmd.Stderr = os.Stderr
			started := false
			defer func() {
				if started {
					cancel()
					_ = cmd.Wait()
				}
			}()
			starts, befores, confirms := 0, 0, 0
			var startup context.Context
			sender := OwnedSender{Promotion: promotion, Slot: slot, Start: func(active context.Context, files []*os.File) (release.HelperSelfIdentity, error) {
				starts++
				startup = active
				cmd.ExtraFiles = files
				if err := cmd.Start(); err != nil {
					return release.HelperSelfIdentity{}, err
				}
				started = true
				return release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture"}, nil
			}}
			before := func(_ context.Context, self release.HelperSelfIdentity) error {
				befores++
				if self.PID != int64(cmd.Process.Pid) || self.ProcessStart != "fixture" {
					return errors.New("identity mismatch")
				}
				if mode == "before" {
					return errors.New("refused")
				}
				return nil
			}
			confirm := func(_ context.Context, self release.HelperSelfIdentity, ack []byte) ([]byte, error) {
				confirms++
				if self.PID != int64(cmd.Process.Pid) || self.ProcessStart != "fixture" || string(ack) != "ack" {
					return nil, errors.New("bad acknowledgement")
				}
				return []byte("continue"), nil
			}
			err = sender.Exchange(ctx, []byte("request"), expected, func(context.Context) error { return nil }, before, confirm)
			if (mode == "ok") != (err == nil) {
				t.Fatalf("mode %s: %v", mode, err)
			}
			wantStarts, wantBefore, wantConfirm := 1, 1, 1
			if mode == "before" {
				wantConfirm = 0
			}
			if mode == "wrong-lease" {
				wantStarts, wantBefore, wantConfirm = 0, 0, 0
			}
			if starts != wantStarts || befores != wantBefore || confirms != wantConfirm {
				t.Fatalf("starts=%d before=%d confirm=%d", starts, befores, confirms)
			}
			if mode != "wrong-lease" {
				if startup == nil || startup.Err() == nil {
					t.Fatal("expected expired startup context before observing live child")
				}
				if err := promotion.Close(); err != nil {
					t.Fatal(err)
				}
				if err := slot.Close(); err != nil {
					t.Fatal(err)
				}
				if rival, e := lock.AcquirePromotion(ctx, pdir, until); e == nil || rival != nil {
					if rival != nil {
						rival.Close()
					}
					t.Fatal("promotion lock lost")
				}
				if rival, e := lock.AcquireSlot(ctx, sdir, until); e == nil || rival != nil {
					if rival != nil {
						rival.Close()
					}
					t.Fatal("slot lock lost")
				}
				if pipe, ok := out.(*os.File); ok {
					if e := pipe.SetReadDeadline(time.Now().Add(5 * time.Second)); e != nil {
						t.Fatal(e)
					}
				}
				var observed [1]byte
				if _, e := io.ReadFull(out, observed[:]); e != nil || observed[0] != 1 {
					t.Fatalf("child did not observe sealed streams: %v", e)
				}
			}
			if retry := sender.Exchange(ctx, []byte("request"), expected, func(context.Context) error { return nil }, before, confirm); retry == nil || starts != wantStarts {
				t.Fatalf("unexpected replay: %v, starts=%d", retry, starts)
			}
			if started {
				if _, err := in.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
				started = false
			}
		})
	}
}

func TestOwnedSenderBoundsPromotionQueueBySlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	state, slotPath := t.TempDir(), t.TempDir()
	if os.Chmod(state, 0700) != nil || os.Chmod(slotPath, 0700) != nil || os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	profile, pi := borrowedState(t, state)
	app, ai := borrowedState(t, slotPath)
	p, err := lock.AcquirePromotion(ctx, lock.Directory{File: profile, Identity: lock.Identity(pi)}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	busy := make(chan lock.Identity, 1)
	releaseGate := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- p.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
			busy <- id
			select {
			case <-releaseGate:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() {
		close(releaseGate)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var expected lock.Identity
	select {
	case expected = <-busy:
	case <-ctx.Done():
		t.Fatal("promotion gate not acquired")
	}
	until := time.Now().Add(150 * time.Millisecond)
	slot, err := lock.AcquireSlot(ctx, lock.Directory{File: app, Identity: lock.Identity(ai)}, until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	sender := OwnedSender{Promotion: p, Slot: slot, Start: func(context.Context, []*os.File) (release.HelperSelfIdentity, error) {
		t.Fatal("started")
		return release.HelperSelfIdentity{}, nil
	}}
	err = sender.Exchange(ctx, []byte("request"), release.HelperIdentity(expected), func(context.Context) error { t.Fatal("inspected before gate"); return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) { return nil, nil })
	if err == nil || time.Now().Before(until) || time.Since(until) > time.Second || ctx.Err() != nil {
		t.Fatal("missed slot deadline", err)
	}
}

func TestOwnedSenderBoundsFirstInspectionBySlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	state, slotPath := t.TempDir(), t.TempDir()
	if os.Chmod(state, 0700) != nil || os.Chmod(slotPath, 0700) != nil || os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	profile, pi := borrowedState(t, state)
	app, ai := borrowedState(t, slotPath)
	p, err := lock.AcquirePromotion(ctx, lock.Directory{File: profile, Identity: lock.Identity(pi)}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var expected lock.Identity
	if err := p.WithFile(ctx, func(_ *os.File, id lock.Identity) error { expected = id; return nil }); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(200 * time.Millisecond)
	slot, err := lock.AcquireSlot(ctx, lock.Directory{File: app, Identity: lock.Identity(ai)}, until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	sender := OwnedSender{Promotion: p, Slot: slot, Start: func(context.Context, []*os.File) (release.HelperSelfIdentity, error) {
		t.Fatal("launched after inspection timed out")
		return release.HelperSelfIdentity{}, nil
	}}
	observations := 0
	inspect := func(active context.Context) error {
		observations++
		if deadline, ok := active.Deadline(); !ok || !deadline.Equal(until) {
			t.Fatalf("inspection deadline %v, want %v", deadline, until)
		}
		<-active.Done()
		return active.Err()
	}
	err = sender.Exchange(ctx, []byte("request"), release.HelperIdentity(expected), inspect,
		func(context.Context, release.HelperSelfIdentity) error { t.Fatal("recorded PID"); return nil },
		func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
			t.Fatal("sent continuation")
			return nil, nil
		})
	if err == nil || observations != 1 || time.Now().Before(until) || time.Since(until) > time.Second || ctx.Err() != nil {
		t.Fatalf("unbounded inspection %d: %v", observations, err)
	}
}
