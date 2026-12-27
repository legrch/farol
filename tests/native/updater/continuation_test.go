//go:build darwin

package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
)

// The continuation is the desktop's answer to the ready ACK alone. This table
// pins that decision without a child process: a valid refused frame is a real
// terminal answer, and writing a continuation after it races the helper's pipe
// closure.
func TestClosedHelperShouldContinueOnlyAfterTheExactReadyFrame(t *testing.T) {
	requestBytes := closedHelperJSON(t, closedHelperRequestFixture())
	ready := closedHelperReadyFrame(t, requestBytes)
	refused := wantRefusedFrame(t, requestBytes, "app_missing")

	other := closedHelperRequestFixture()
	other["operationId"] = strings.Repeat("2", 32)
	wrongOperation := closedHelperReadyFrame(t, closedHelperJSON(t, other))
	if bytes.Equal(ready, wrongOperation) {
		t.Fatal("fixture does not distinguish operation IDs")
	}

	cases := []struct {
		name string
		ack  []byte
		want bool
	}{
		{"exact ready frame", ready, true},
		{"exact refused frame", refused, false},
		{"empty", nil, false},
		{"malformed", []byte(`{"schema":`), false},
		{"oversized", bytes.Repeat([]byte("x"), 4097), false},
		{"ready frame with trailing byte", append(append([]byte(nil), ready...), '\n'), false},
		{"ready frame for another operation", wrongOperation, false},
		{"wrong kind", bytes.Replace(ready, []byte(protocolapp.ClosedPredecessorReady), []byte(protocolapp.Refused), 1), false},
	}
	ctx := t.Context()
	bound, err := protocolapp.Bind(ctx, requestBytes, inputapp.NewRequests(inputnative.JSONDecoder{}), protocolapp.Codecs{Protocol: protocolnative.JSONCodec{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		result, err := bound.ConfirmClosed(ctx, protocolapp.ConfirmClosedQuery{Frame: c.ack})
		if c.want {
			if err != nil || result == nil {
				t.Fatalf("%s: no bound continuation: %v", c.name, err)
			}
			if _, err := bound.ValidateContinuation(ctx, protocolapp.ValidateContinuationQuery{Frame: result.Continuation}); err != nil {
				t.Fatal(err)
			}
		} else if err == nil || result != nil {
			t.Fatalf("%s: issued continuation", c.name)
		}
		if got := closedHelperShouldContinue(requestBytes, c.ack); got != c.want {
			t.Errorf("%s: continue = %v, want %v", c.name, got, c.want)
		}
	}
	if closedHelperShouldContinue([]byte(`not a request`), ready) {
		t.Error("an unbindable request released the helper")
	}
}

func closedHelperReadyFrame(t *testing.T, requestBytes []byte) []byte {
	t.Helper()
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), requestBytes)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := protocol.BuildHandoff(context.Background(), protocolapp.ClosedPredecessorReady, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ready
}

// TestClosedSenderComposition exercises a disposable child and real framing and
// custody. It does not launch an installed helper or perform an update.
func TestClosedSenderComposition(t *testing.T) {
	const childEnv = "FAROL_TEST_CLOSED_COMPOSITION_CHILD"
	if mode := os.Getenv(childEnv); mode != "" {
		input, channels, held, err := (updaternative.OwnedCustody{}).TakeClosed()
		if err != nil {
			t.Fatal(err)
		}
		defer input.Close()
		defer channels.Close()
		if err = held.Borrow(func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		until := time.Now().Add(6 * time.Second)
		request, err := input.Read(ctx, until)
		if err != nil {
			t.Fatal(err)
		}
		binder := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}
		bound, err := binder.Bind(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		ackBound := bound
		if mode == "stale" {
			other := closedHelperRequestFixture()
			other["operationId"] = strings.Repeat("2", 32)
			ackBound, err = binder.Bind(ctx, closedHelperJSON(t, other))
			if err != nil {
				t.Fatal(err)
			}
		}
		ack, err := ackBound.BuildHandoff(ctx, protocolapp.ClosedPredecessorReady, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = channels.Emit(ctx, until, ack); err != nil {
			t.Fatal(err)
		}
		continuation, err := channels.AwaitContinue(ctx, until)
		if mode == "success" || mode == "wrong-terminal" {
			if err != nil {
				t.Fatal(err)
			}
			if err = bound.ValidateContinuation(ctx, continuation); err != nil {
				t.Fatal(err)
			}
			id := strings.Repeat("1", 32)
			if mode == "wrong-terminal" {
				id = strings.Repeat("9", 32)
			}
			if _, err = fmt.Fprintf(os.Stdout, "{\"phase\": \"verified\", \"operationId\": \"%s\"}\n", id); err != nil {
				t.Fatal(err)
			}
			// This is the disposable reexec. Do not append the test runner's PASS line.
			os.Exit(0)
		} else if err == nil || len(continuation) != 0 {
			t.Fatal("unexpected continuation")
		}
		return
	}
	for _, mode := range []string{"success", "stale", "changed", "wrong-terminal"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			until := time.Now().Add(7 * time.Second)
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
			profile, err := os.Open(profilePath)
			if err != nil {
				t.Fatal(err)
			}
			defer profile.Close()
			slotDir, err := os.Open(slotPath)
			if err != nil {
				t.Fatal(err)
			}
			defer slotDir.Close()
			pi, err := closedHelperNativeIdentity(profile)
			if err != nil {
				t.Fatal(err)
			}
			si, err := closedHelperNativeIdentity(slotDir)
			if err != nil {
				t.Fatal(err)
			}
			dir := func(f *os.File, id map[string]any) lock.Directory {
				return lock.Directory{File: f, Identity: lock.Identity{Device: id["device"].(string), Inode: id["inode"].(string)}}
			}
			promotion, err := lock.AcquirePromotion(ctx, dir(profile, pi), until)
			if err != nil {
				t.Fatal(err)
			}
			defer promotion.Close()
			slot, err := lock.AcquireSlot(ctx, dir(slotDir, si), until)
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			var lease lock.Identity
			if err := promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error { lease = id; return nil }); err != nil {
				t.Fatal(err)
			}
			fixture := closedHelperRequestFixture()
			fixture["leaseIdentity"] = map[string]any{"device": lease.Device, "inode": lease.Inode}
			stagedPath := t.TempDir()
			var staged unix.Stat_t
			if err := unix.Stat(stagedPath, &staged); err != nil {
				t.Fatal(err)
			}
			fixture["stagedIdentity"] = map[string]any{"device": fmt.Sprint(staged.Dev), "inode": fmt.Sprint(staged.Ino), "birthtimeNs": fmt.Sprint(staged.Btim.Sec*1e9 + staged.Btim.Nsec)}
			request := closedHelperJSON(t, fixture)
			binder := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}
			bound, err := binder.Bind(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := bound.Request(ctx)
			if err != nil {
				t.Fatal(err)
			}
			closure := updaterdomain.Closure{Receipt: *parsed.Predecessor, Desktop: release.HelperSelfIdentity{PID: parsed.PID, ProcessStart: parsed.ProcessStart}, MarkerAbsent: true, Drained: true, ProcessGone: true}
			session := updaterdomain.RequestClosedUpdate()
			ownership := updaterdomain.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: updaterdomain.EngineAbsent, PreviousWriterGone: true, PreviousHelperGone: true}
			if session.Route(updaterdomain.EngineAbsent) != updaterdomain.ClaimProfile || !session.BeginInspection() || !session.MaySettleLocally(ownership) || !session.AdmitClosure(release.HelperSelfIdentity{}, closure, closure) {
				t.Fatal("closure admission")
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestClosedSenderComposition$")
			cmd.Env = append(os.Environ(), childEnv+"="+mode)
			var output bytes.Buffer
			child := updaternative.NewChildExit()
			cmd.Stdout = child.Output()
			cmd.WaitDelay = time.Second
			cmd.Stderr = &output
			starts := 0
			// The launcher lends the two claims of the profile where the sender leaves room.
			var claims [2]*os.File
			for i := range claims {
				if claims[i], err = os.CreateTemp(t.TempDir(), "claim-"); err != nil {
					t.Fatal(err)
				}
				defer claims[i].Close()
			}
			native := updaternative.OwnedSender{Promotion: promotion, Slot: slot, Start: func(_ context.Context, target release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
				if target != release.Build(parsed.Target) {
					t.Fatal("helper image target changed")
				}
				starts++
				if len(files) != 7 || files[4] != nil || files[5] != nil {
					t.Fatal("no room for the claims of the profile")
				}
				copy(files[4:6], claims[:])
				cmd.ExtraFiles = files
				if err := cmd.Start(); err != nil {
					return release.HelperSelfIdentity{}, err
				}
				id := release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture-child"}
				return id, child.Retain(cmd, id)
			}}
			checks := &compositionChecks{closure: closure, changed: mode == "changed"}
			sender := updaterapp.Sender{Protocols: binder, Checks: checks, Exchange: native}
			result, sendErr := sender.Send(ctx, updaterapp.SendCommand{Session: session, Input: request, Record: strings.Repeat("a", 64)})
			if starts != 1 {
				t.Fatalf("starts=%d send=%v", starts, sendErr)
			}
			if mode == "success" || mode == "wrong-terminal" {
				if sendErr != nil || result == nil || result.Record != strings.Repeat("c", 64) {
					t.Fatalf("send: %+v %v", result, sendErr)
				}
				copy := *result
				if err := result.Finish(ctx, child, checks); (err == nil) != (mode == "success") {
					t.Fatalf("finish %s: %v", mode, err)
				}
				if err := copy.Finish(ctx, child, checks); err == nil {
					t.Fatal("second completion")
				}
			} else if sendErr == nil || result != nil {
				t.Fatalf("unexpected result=%+v err=%v", result, sendErr)
			}
			if err := child.Join(ctx); err != nil {
				t.Fatal("child did not finish", err)
			}
			if !cmd.ProcessState.Success() {
				t.Fatalf("child: %s", output.String())
			}
			if checks.installed != (mode == "success") {
				t.Fatal("measured target without exact terminal frame")
			}
			if checks.records != 2 || checks.inspections != map[bool]int{true: 2, false: 3}[mode == "stale"] {
				t.Fatalf("records=%d inspections=%d", checks.records, checks.inspections)
			}
			if _, err := sender.Send(ctx, updaterapp.SendCommand{Session: session, Input: request, Record: strings.Repeat("a", 64)}); err == nil || starts != 1 {
				t.Fatal("replayed")
			}
		})
	}
}

type compositionChecks struct {
	installed            bool
	closure              updaterdomain.Closure
	changed              bool
	records, inspections int
	helper               release.HelperSelfIdentity
}

func (f *compositionChecks) Record(_ context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (string, error) {
	f.records++
	if op.ID != strings.Repeat("1", 32) || f.records > 2 || record != strings.Repeat(string(rune('a'+f.records-1)), 64) || child.PID <= 1 {
		return "", errors.New("record chain")
	}
	if f.records == 1 {
		if child.ProcessStart != "" {
			return "", errors.New("unexpected start")
		}
		f.helper.PID = child.PID
	} else if child.PID != f.helper.PID || child.ProcessStart != "fixture-child" {
		return "", errors.New("helper identity")
	} else {
		f.helper = child
	}
	return strings.Repeat(string(rune('a'+f.records)), 64), nil
}
func (f *compositionChecks) Inspect(_ context.Context, req release.HelperRequest, record string, child release.HelperSelfIdentity, ack bool) (updaterdomain.Closure, error) {
	f.inspections++
	if req.PID != f.closure.Desktop.PID || req.ProcessStart != f.closure.Desktop.ProcessStart {
		return updaterdomain.Closure{}, errors.New("desktop")
	}
	if f.inspections == 1 {
		if record != strings.Repeat("a", 64) || child != (release.HelperSelfIdentity{}) || ack {
			return updaterdomain.Closure{}, errors.New("initial observation")
		}
	} else if record != strings.Repeat("c", 64) || child != f.helper || ack != (f.inspections == 3) {
		return updaterdomain.Closure{}, errors.New("observation chain")
	}
	result := f.closure
	if ack && f.changed {
		result.Receipt.LastQuitSHA256 = strings.Repeat("7", 64)
	}
	return result, nil
}

func (f *compositionChecks) Installed(_ context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (updaterdomain.Closure, error) {
	if f.installed || op.ID != strings.Repeat("1", 32) || record != strings.Repeat("c", 64) || child != f.helper {
		return updaterdomain.Closure{}, errors.New("wrong completion")
	}
	f.installed = true
	return f.closure, nil
}
