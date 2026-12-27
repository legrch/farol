//go:build darwin || linux

package lock

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// The reexecuted test is a real child retaining the two inherited open
// descriptions. Its input is the complete continuation stream until EOF.
func TestStartOwnedTransfersBothLeases(t *testing.T) {
	const flag = "FAROL_TEST_OWNED_CHILD"
	if mode := os.Getenv(flag); mode != "" {
		promotion, slot := os.NewFile(5, "promotion"), os.NewFile(9, "slot")
		if promotion == nil || slot == nil {
			os.Exit(90)
		}
		if _, e := promotion.Stat(); e != nil {
			os.Exit(91)
		}
		if _, e := slot.Stat(); e != nil {
			os.Exit(92)
		}
		ack := []byte("ack")
		if mode == "wrong" {
			ack = []byte("bad")
		} else if mode == "trailing" {
			ack = []byte("ackx")
		}
		if _, e := os.Stdout.Write(ack); e != nil {
			os.Exit(93)
		}
		if mode != "stalled" {
			if os.Stdout.Close() != nil {
				os.Exit(97)
			}
		}
		got, e := io.ReadAll(os.Stdin)
		if e != nil {
			os.Exit(94)
		}
		want := []byte("continue")
		if mode != "ok" && mode != "delayed" {
			want = nil
		}
		if !bytes.Equal(got, want) {
			os.Exit(95)
		}
		// Witness EOF and retain both locks until the parent explicitly releases us.
		release, observed := os.NewFile(3, "release"), os.NewFile(4, "observed")
		if _, e := observed.Write([]byte{1}); e != nil {
			os.Exit(98)
		}
		var signal [1]byte
		if _, e := io.ReadFull(release, signal[:]); e != nil || signal[0] != 1 {
			os.Exit(99)
		}
		if promotion.Close() != nil || slot.Close() != nil {
			os.Exit(96)
		}
		os.Exit(0)
	}
	for _, mode := range []string{"ok", "wrong", "trailing", "stalled", "delayed"} {
		t.Run(mode, func(t *testing.T) {
			profile, installation := setup(t), setup(t)
			profile.put(t, "promotion.lease", 0600)
			until := time.Now().Add(time.Minute)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			promotion, err := AcquirePromotion(ctx, profile.dir, until)
			if err != nil {
				t.Fatal(err)
			}
			defer promotion.Close()
			slotUntil := until
			if mode == "stalled" || mode == "delayed" {
				slotUntil = time.Now().Add(time.Second)
			}
			slot, err := AcquireSlot(ctx, installation.dir, slotUntil)
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartOwnedTransfersBothLeases$")
			cmd.Env = append(os.Environ(), flag+"="+mode)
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
			releaseRead, releaseWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer releaseRead.Close()
			defer releaseWrite.Close()
			observedRead, observedWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer observedRead.Close()
			defer observedWrite.Close()
			inputClosed := false
			started := false
			defer func() {
				if started {
					cancel()
					_ = cmd.Wait()
				}
			}()
			starts, confirms, sends := 0, 0, 0
			checkHeld := func() {
				probe(t, profile, "promotion.lease", true)
				rival, e := AcquireSlot(ctx, installation.dir, until)
				if rival != nil {
					_ = rival.Close()
					t.Fatal("competitor acquired slot")
				}
				failure(t, e, "update_busy", false, false)
			}
			err = StartOwned(ctx, promotion, slot, promotion.owner.filePin.identity(),
				func(effective context.Context, p, s *os.File) ([]byte, error) {
					starts++
					cmd.ExtraFiles = []*os.File{releaseRead, observedWrite, p, nil, nil, nil, s}
					if e := cmd.Start(); e != nil {
						return nil, e
					}
					started = true
					if e := releaseRead.Close(); e != nil {
						return nil, e
					}
					if e := observedWrite.Close(); e != nil {
						return nil, e
					}
					deadline, ok := effective.Deadline()
					if !ok {
						return nil, errors.New("missing deadline")
					}
					pipe, ok := output.(*os.File)
					if !ok {
						return nil, errors.New("stdout is not a file")
					}
					if e := pipe.SetReadDeadline(deadline); e != nil {
						return nil, e
					}
					frame, err := io.ReadAll(io.LimitReader(output, 4097))
					if mode == "stalled" && (!deadline.Equal(slotUntil) || !errors.Is(err, os.ErrDeadlineExceeded) || string(frame) != "ack") {
						t.Fatalf("expected full ACK without EOF at slot deadline, got %q, %v, %v", frame, err, deadline)
					}
					return frame, err
				},
				func(_ context.Context, ack []byte) ([]byte, error) {
					confirms++
					if !bytes.Equal(ack, []byte("ack")) {
						return nil, errors.New("wrong acknowledgement")
					}
					return []byte("continue"), nil
				},
				func(effective context.Context, frame []byte) error {
					sends++
					// StartOwned has closed the originals before this callback; exclusion
					// therefore comes from the child, not the parent.
					checkHeld()
					n, writeErr := input.Write(frame)
					if writeErr == nil && n != len(frame) {
						writeErr = io.ErrShortWrite
					}
					if mode == "delayed" {
						<-effective.Done()
					}
					closeErr := input.Close()
					inputClosed = true
					return errors.Join(writeErr, closeErr)
				})
			expectedConfirms := 1
			if mode == "stalled" {
				expectedConfirms = 0
			}
			if starts != 1 || confirms != expectedConfirms {
				t.Fatalf("starts=%d confirms=%d", starts, confirms)
			}
			if mode == "stalled" || mode == "delayed" {
				var failure *Failure
				expectedSends := 0
				if mode == "delayed" {
					expectedSends = 1
				}
				if !errors.As(err, &failure) || !failure.Uncertain || sends != expectedSends {
					t.Fatalf("stalled: err=%v sends=%d", err, sends)
				}
				if ctx.Err() != nil {
					t.Fatal("parent deadline expired")
				}
				replay := StartOwned(ctx, promotion, slot, promotion.owner.filePin.identity(),
					func(context.Context, *os.File, *os.File) ([]byte, error) { starts++; return nil, nil },
					func(context.Context, []byte) ([]byte, error) { confirms++; return nil, nil },
					func(context.Context, []byte) error { sends++; return nil })
				if replay == nil || starts != 1 || confirms != expectedConfirms || sends != expectedSends {
					t.Fatalf("replay: err=%v starts=%d confirms=%d sends=%d", replay, starts, confirms, sends)
				}
			}
			if mode == "ok" {
				if err != nil || sends != 1 {
					t.Fatalf("success: err=%v sends=%d", err, sends)
				}
			} else if mode != "delayed" {
				if err == nil || sends != 0 {
					t.Fatalf("wrong ack: err=%v sends=%d", err, sends)
				}
				// On failure the caller remains responsible for the original owners.
				if e := promotion.Close(); e != nil {
					t.Fatal(e)
				}
				if e := slot.Close(); e != nil {
					t.Fatal(e)
				}
			}
			checkHeld()
			if !inputClosed {
				if e := input.Close(); e != nil {
					t.Fatal(e)
				}
			}
			if e := observedRead.SetReadDeadline(time.Now().Add(5 * time.Second)); e != nil {
				t.Fatal(e)
			}
			var observed [1]byte
			if _, e := io.ReadFull(observedRead, observed[:]); e != nil || observed[0] != 1 {
				t.Fatalf("child did not witness EOF: %v", e)
			}
			checkHeld()
			if _, e := releaseWrite.Write([]byte{1}); e != nil {
				t.Fatal(e)
			}
			err = cmd.Wait()
			started = false
			if err != nil {
				t.Fatal(err)
			}
			probe(t, profile, "promotion.lease", false)
			rival, err := AcquireSlot(ctx, installation.dir, until)
			if err != nil {
				t.Fatal(err)
			}
			if err := rival.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
