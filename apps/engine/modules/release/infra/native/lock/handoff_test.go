//go:build darwin || linux

package lock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSlotTransferHoldsAcrossParentClose(t *testing.T) {
	const flag = "FAROL_TEST_SLOT_TRANSFER"
	if path := os.Getenv(flag); path != "" {
		parent, err := os.Open(path)
		if err != nil {
			os.Exit(90)
		}
		defer parent.Close()
		// The identity is established from the independently opened named directory.
		var st unix.Stat_t
		if unix.Fstat(int(parent.Fd()), &st) != nil {
			os.Exit(92)
		}
		dir := Directory{File: parent, Identity: metadata(st).identity()}
		borrowed := os.NewFile(9, "slot")
		inherited, err := InheritSlot(context.Background(), dir, borrowed, time.Now().Add(time.Minute))
		if err != nil {
			os.Exit(93)
		}
		if borrowed.Close() != nil {
			os.Exit(94)
		}
		if inherited.Verify(context.Background()) != nil {
			os.Exit(95)
		}
		if _, err := os.Stdout.Write([]byte{1}); err != nil {
			os.Exit(96)
		}
		var signal [1]byte
		if _, err := os.Stdin.Read(signal[:]); err != nil || signal[0] != 1 {
			os.Exit(97)
		}
		if inherited.Verify(context.Background()) != nil || inherited.Close() != nil {
			os.Exit(98)
		}
		os.Exit(0)
	}
	f := setup(t)
	until := time.Now().Add(time.Minute)
	slot, err := AcquireSlot(t.Context(), f.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	copy := *slot
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSlotTransferHoldsAcrossParentClose$")
	cmd.Env = append(os.Environ(), flag+"="+f.path)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	started := false
	defer func() {
		if started {
			cancel()
			_ = cmd.Wait()
		}
	}()
	err = slot.StartWithSlot(ctx, func(file *os.File, id Identity) error {
		if id != f.dir.Identity {
			return errors.New("wrong slot identity")
		}
		cmd.ExtraFiles = []*os.File{nil, nil, nil, nil, nil, nil, file}
		err := cmd.Start()
		started = err == nil
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var ready [1]byte
	if _, err := output.Read(ready[:]); err != nil || ready[0] != 1 {
		t.Fatal("child did not inherit slot", err)
	}
	if copy.StartWithSlot(ctx, func(*os.File, Identity) error { t.Fatal("second transfer"); return nil }) == nil {
		t.Fatal("transfer replayed through copy")
	}
	if err := slot.Close(); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(f.path, "Farol.app")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(app, app+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	rival, err := AcquireSlot(ctx, f.dir, until)
	if rival != nil {
		_ = rival.Close()
		t.Fatal("rival acquired slot while child held it")
	}
	failure(t, err, "update_busy", false, false)
	if _, err := input.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	started = false
	if err != nil {
		t.Fatal(err)
	}
	rival, err = AcquireSlot(ctx, f.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	if err := rival.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSlotTransferRejectsWrongOrUnlockedDescriptor(t *testing.T) {
	first, other := setup(t), setup(t)
	until := time.Now().Add(time.Minute)
	unlocked, err := os.Open(first.path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlocked.Close()
	if got, err := InheritSlot(t.Context(), first.dir, unlocked, until); err == nil || got != nil {
		if got != nil {
			_ = got.Close()
		}
		t.Fatal("accepted unlocked descriptor")
	}
	slot, err := AcquireSlot(t.Context(), first.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	if got, err := InheritSlot(t.Context(), first.dir, unlocked, until); err == nil || got != nil {
		t.Fatal("accepted independent open while another description held the lock")
	}
	if got, err := AcquireSlot(t.Context(), first.dir, until); err == nil || got != nil {
		t.Fatal("failed transfer released the original owner")
	}
	calls := 0
	err = slot.StartWithSlot(t.Context(), func(file *os.File, _ Identity) error {
		calls++
		if got, err := InheritSlot(t.Context(), other.dir, file, until); err == nil || got != nil {
			if got != nil {
				_ = got.Close()
			}
			t.Fatal("accepted crossed descriptor")
		}
		changed := Directory{File: other.dir.File, Identity: first.dir.Identity}
		if got, err := InheritSlot(t.Context(), changed, file, until); err == nil || got != nil {
			if got != nil {
				_ = got.Close()
			}
			t.Fatal("accepted wrong parent identity")
		}
		return errors.New("reply lost")
	})
	if err == nil {
		t.Fatal("lost reply accepted")
	}
	if slot.StartWithSlot(t.Context(), func(*os.File, Identity) error { calls++; return nil }) == nil || calls != 1 {
		t.Fatal("replayed failed transfer", calls)
	}
}

func TestOwnedHandoffConsumesEveryUncertainAttempt(t *testing.T) {
	for _, step := range []string{"ack lost", "ack oversized", "cancel before confirm", "confirm failed", "empty continuation", "cancel after confirm", "promotion changed", "write lost", "write late"} {
		t.Run(step, func(t *testing.T) {
			state, installation := setup(t), setup(t)
			state.put(t, "promotion.lease", 0600)
			promotion := state.acquire(t, true, hooks{})
			slot, err := AcquireSlot(t.Context(), installation.dir, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			starts, checks, writes := 0, 0, 0
			start := func(_ context.Context, _, _ *os.File) ([]byte, error) {
				starts++
				switch step {
				case "ack lost":
					return nil, errors.New("lost")
				case "ack oversized":
					return make([]byte, 4097), nil
				case "cancel before confirm":
					cancel()
				}
				return []byte("ack"), nil
			}
			confirm := func(_ context.Context, ack []byte) ([]byte, error) {
				checks++
				if string(ack) != "ack" {
					t.Fatal("unconfirmed frame")
				}
				switch step {
				case "confirm failed":
					return nil, errors.New("stale")
				case "empty continuation":
					return nil, nil
				case "cancel after confirm":
					cancel()
				case "promotion changed":
					if err := os.Rename(filepath.Join(state.path, "promotion.lease"), filepath.Join(state.path, "old")); err != nil {
						t.Fatal(err)
					}
					state.put(t, "promotion.lease", 0600)
				}
				return []byte("continue"), nil
			}
			send := func(_ context.Context, frame []byte) error {
				writes++
				if string(frame) != "continue" || promotion.Verify(ctx) == nil || slot.Verify(ctx) == nil {
					t.Fatal("premature send")
				}
				if step == "write late" {
					cancel()
					return nil
				}
				return errors.New("closed pipe")
			}
			err = StartOwned(ctx, promotion, slot, promotion.owner.filePin.identity(), start, confirm, send)
			var unknown *Failure
			if !errors.As(err, &unknown) || !unknown.UpdaterUnknown() {
				t.Fatalf("expected unknown: %v", err)
			}
			if StartOwned(t.Context(), promotion, slot, promotion.owner.filePin.identity(), start, confirm, send) == nil || starts != 1 || checks > 1 {
				t.Fatal("replayed attempt")
			}
			if step == "write lost" || step == "write late" {
				if writes != 1 {
					t.Fatal("missing send")
				}
			} else if writes != 0 {
				t.Fatal("sent without confirmation")
			}
		})
	}
}

// A callback queued while promotion is transferred must not enter after the
// transfer and hold the owner's gate while StartOwned closes the original.
func TestPromotionWithFileCannotEnterAfterTransfer(t *testing.T) {
	state := setup(t)
	state.put(t, "promotion.lease", 0600)
	promotion := state.acquire(t, true, hooks{})
	defer promotion.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	transfer := make(chan error, 1)
	go func() {
		transfer <- promotion.StartWithPromotion(t.Context(), func(*os.File, Identity) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	callback := make(chan struct{}, 1)
	borrowed := make(chan error, 1)
	copy := *promotion
	go func() {
		borrowed <- copy.WithFile(t.Context(), func(*os.File, Identity) error {
			callback <- struct{}{}
			return nil
		})
	}()
	close(release)
	if err := <-transfer; err != nil {
		t.Fatal(err)
	}
	if err := <-borrowed; err == nil {
		t.Fatal("borrowed promotion after transfer")
	}
	select {
	case <-callback:
		t.Fatal("callback entered after transfer")
	default:
	}
	if err := promotion.Close(); err != nil {
		t.Fatal(err)
	}
}
