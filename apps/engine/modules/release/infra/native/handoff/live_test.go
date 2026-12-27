package handoff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"golang.org/x/sys/unix"
)

// Pure bounded parser regression; this test performs no native observation.
func TestLiveRecordDeterministicStrictFields(t *testing.T) {
	for _, data := range []string{`{"schema":1,"schema":1}`, `{"private":"\ud800"}`, `[]`, `{"pid":1} true`, `{"pid":1,"pid":2}`} {
		if _, err := recordFields([]byte(data)); err == nil {
			t.Fatal("ambiguous record accepted", data)
		}
	}
	fields, err := recordFields([]byte(`{"schema":1,"pid":2,"startedAt":"2026-10-18T00:00:00Z","bootTime":"fixture","processStart":"birth"}`))
	if err != nil || len(fields) != 5 {
		t.Fatal(fields, err)
	}
}

func TestLiveRecordDeterministicOriginalMarker(t *testing.T) {
	for _, boot := range []string{"null", "0", "1792000000000"} {
		wire := fmt.Sprintf(`{"schema":1,"pid":42,"startedAt":"2026-10-18T00:00:00.000Z","bootTime":%s,"processStart":"birth"}`, boot)
		if at, _, err := liveMarker([]byte(wire), 42, "birth"); err != nil || at != "2026-10-18T00:00:00.000Z" {
			t.Fatal("original producer refused", wire, err)
		}
		if _, _, err := liveMarker([]byte(wire), 43, "birth"); err != errRunMarkerMismatch {
			t.Fatal("crossed process refusal changed", err)
		}
		if _, _, err := liveMarker([]byte(wire), 42, "other"); err != errRunMarkerMismatch {
			t.Fatal("crossed birth refusal changed", err)
		}
	}
}

// Match the actual current RunMarkerSchema values. This validates record shape,
// not process identity, authoritative lease custody or a trusted clock source.
func TestLiveRecordDeterministicProducerSchema(t *testing.T) {
	wire := func(at, boot string) []byte {
		return []byte(fmt.Sprintf(`{"schema":1,"pid":42,"startedAt":%q,"bootTime":%s,"processStart":"birth"}`, at, boot))
	}
	for _, boot := range []string{`{}`, `[]`, `true`, `"0"`, `-1`, `0.25`, `9007199254740992`, `1e20`} {
		if _, _, err := liveMarker(wire("2026-10-18T00:00:00.000Z", boot), 42, "birth"); err != errRunMarkerMismatch {
			t.Error("malformed producer boot time accepted", boot, err)
		}
	}
	for _, at := range []string{"2026-10-18T00:00:00Z", "2026-10-18T00:00:00.00Z", "2026-10-18T00:00:00.0000Z", "2026-10-18T00:00:00.000+00:00", "2026-02-30T00:00:00.000Z"} {
		if _, _, err := liveMarker(wire(at, "null"), 42, "birth"); err != errRunMarkerMismatch {
			t.Error("noncanonical producer timestamp accepted", at, err)
		}
	}
	for _, boot := range []string{"null", "0", "-0", "0.0", "1e3", "1792000000000", "9007199254740991"} {
		if at, _, err := liveMarker(wire("2026-10-18T00:00:00.000Z", boot), 42, "birth"); err != nil || at != "2026-10-18T00:00:00.000Z" {
			t.Error("valid producer values refused", boot, err)
		}
	}
}

type liveBoundWaiter struct {
	calls               int
	until, contextUntil time.Time
	waitErr, absentErr  error
	awaits              int
}

func (w *liveBoundWaiter) ConfirmIdentity(context.Context, time.Time) error { return nil }
func (w *liveBoundWaiter) WaitExit(ctx context.Context, until time.Time) error {
	w.calls++
	w.until = until
	w.contextUntil, _ = ctx.Deadline()
	return w.waitErr
}
func (w *liveBoundWaiter) AwaitAbsence(context.Context, time.Time) error {
	w.awaits++
	return w.absentErr
}

// Real disposable route/borrow/cleanup with a symbolic prepared waiter. This
// proves wrapper lifetime only, not actual process absence or writer admission.
func TestLiveWaitExitNativeKeepsWrapperBound(t *testing.T) {
	if os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled physical Live wrapper lifetime")
	}
	for _, boundary := range []string{"final-route-return", "final-route-cleanup"} {
		t.Run(boundary, func(t *testing.T) {
			f := newFixture(t)
			waiter := &liveBoundWaiter{}
			live, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, waiter, time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			released := false
			defer func() {
				if !released {
					close(release)
				}
			}()
			visits, final, blocked := 0, false, false
			live.route.reopen = func(ctx context.Context, p string) (int, int, error) {
				home, state, err := fixtureRoute(ctx, p)
				if err == nil {
					visits++
					if visits == 2 {
						final = true
						if boundary == "final-route-return" {
							close(entered)
							<-release
						}
					}
				}
				return home, state, err
			}
			n := nativeCalls{close: func(fd int) error {
				err := unix.Close(fd)
				if boundary == "final-route-cleanup" && final && !blocked {
					blocked = true
					close(entered)
					<-release
				}
				return err
			}}
			until := time.Now().Add(time.Second)
			done := make(chan error, 1)
			go func() { done <- live.WaitExit(context.WithValue(context.Background(), nativeKey{}, n), until) }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatal("wrapper did not reach final owned boundary before the original bound", err)
			}
			var premature *error
			select {
			case early := <-done:
				premature = &early
				t.Error("wrapper detached entered native work or cleanup")
			default:
			}
			time.Sleep(time.Until(until) + time.Millisecond)
			// Observe custody after expiry while the entered boundary is still held.
			if premature == nil {
				select {
				case early := <-done:
					premature = &early
					t.Error("expired wrapper detached entered native work or cleanup")
				default:
				}
			}
			close(release)
			released = true
			if premature != nil {
				err = *premature
			} else {
				err = <-done
			}
			if err == nil || !errors.Is(err, ErrCanceled) || !errors.Is(err, context.DeadlineExceeded) {
				t.Error("wrapper returned late success after the shorter original wait bound")
			}
			if waiter.calls != 1 || !waiter.until.Equal(until) || !waiter.contextUntil.Equal(until) {
				t.Error("shorter captured wait bound did not cover the complete native wrapper")
			}
			f.assertCustody()
		})
	}
}

// Real disposable receipt/route/borrow with a symbolic process waiter. No
// original process, production profile, application launch or writer admission.
func TestLiveQuitNativeKeepsFirstReceiptAcrossRefusal(t *testing.T) {
	if os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled physical Quit receipt custody")
	}
	for _, offline := range []bool{false, true} {
		for _, replacement := range []bool{false, true} {
			t.Run(fmt.Sprint(offline, "/", replacement), func(t *testing.T) {
				f := newFixture(t)
				waiter := &liveBoundWaiter{}
				live, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, waiter, time.Now().Add(time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				live.route.reopen = fixtureRoute
				running := filepath.Join(f.statePath, "running.json")
				if !offline {
					marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
					must(t, os.WriteFile(running, []byte(marker), 0600))
					must(t, live.CaptureMarker(context.Background()))
					must(t, live.ConfirmIdentity(context.Background()))
					must(t, os.Remove(running))
					must(t, live.WaitExit(context.Background(), time.Now().Add(time.Second)))
				}
				first := true
				live.route.now = func() time.Time {
					if first {
						first = false
						must(t, os.WriteFile(running, []byte("{}"), 0600))
					}
					return f.v.now()
				}
				wantCode(t, live.VerifyQuit(context.Background(), offline), ErrRunningMarker)
				must(t, os.Remove(running))
				if replacement {
					f.writeQuit(goodQuit + "\n")
				}
				err = live.VerifyQuit(context.Background(), offline)
				if replacement {
					wantCode(t, err, ErrQuitChanged)
				} else if err != nil {
					t.Fatal("original receipt could not be rechecked", err)
				}
				f.assertCustody()
			})
		}
	}
}

// Disposable physical records with a symbolic process waiter only. Entered
// reads return synchronously; no later record I/O may start after the bound.
func TestLiveNativeCallbacksKeepOriginalDeadline(t *testing.T) {
	if os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled bounded Live record observation")
	}
	for _, kind := range []string{"marker", "quit"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			live, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, &liveBoundWaiter{}, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			live.route.reopen = fixtureRoute
			live.route.now = f.v.now
			if kind == "marker" {
				marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
				must(t, os.WriteFile(filepath.Join(f.statePath, "running.json"), []byte(marker), 0600))
			}
			live.until = time.Now().Add(200 * time.Millisecond)
			reads := 0
			n := nativeCalls{read: func(fd int, data []byte) (int, error) {
				reads++
				count, e := unix.Read(fd, data)
				if reads == 1 {
					time.Sleep(time.Until(live.until) + time.Millisecond)
				}
				return count, e
			}}
			ctx := context.WithValue(context.Background(), nativeKey{}, n)
			if kind == "marker" {
				err = live.CaptureMarker(ctx)
			} else {
				err = live.VerifyQuit(ctx, true)
			}
			if !errors.Is(err, ErrCanceled) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("late observation not refused", err)
			}
			if reads != 1 {
				t.Fatal("additional record reads began after the original end", reads)
			}
			f.assertCustody()
		})
	}
}

func TestLiveNativeCopiesShareObservationConsumption(t *testing.T) {
	if os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled copied Live custody")
	}
	for _, kind := range []string{"marker", "wait", "quit"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			waiter := &liveBoundWaiter{}
			live, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, waiter, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			live.route.reopen = fixtureRoute
			live.route.now = f.v.now
			if kind == "quit" {
				copied := *live
				must(t, live.VerifyQuit(context.Background(), true))
				f.writeQuit(goodQuit + "\n")
				wantCode(t, copied.VerifyQuit(context.Background(), true), ErrQuitChanged)
			} else {
				running := filepath.Join(f.statePath, "running.json")
				marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
				must(t, os.WriteFile(running, []byte(marker), 0600))
				if kind == "marker" {
					copied := *live
					must(t, live.CaptureMarker(context.Background()))
					wantCode(t, copied.CaptureMarker(context.Background()), ErrRunningMarker)
				} else {
					must(t, live.CaptureMarker(context.Background()))
					must(t, live.ConfirmIdentity(context.Background()))
					copied := *live
					must(t, os.Remove(running))
					until := time.Now().Add(time.Second)
					must(t, live.WaitExit(context.Background(), until))
					wantCode(t, copied.WaitExit(context.Background(), until), ErrProcessUnknown)
					if waiter.calls != 1 {
						t.Fatal("copied owner issued another wait", waiter.calls)
					}
				}
			}
			f.assertCustody()
		})
	}
}

// Disposable profile route and a scripted waiter; no installed app is accessed.
func TestUpdateQuitProceedsAfterNonCleanDrain(t *testing.T) {
	for _, leftover := range []bool{false, true} {
		t.Run(fmt.Sprint(leftover), func(t *testing.T) {
			f := newFixture(t)
			f.writeQuit(`{"schema":1,"at":"2026-10-15T12:00:01Z","drained":false,"unconfirmed":["work"]}`)
			running := filepath.Join(f.statePath, "running.json")
			marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
			must(t, os.WriteFile(running, []byte(marker), 0600))
			l, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, &liveBoundWaiter{}, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			l.route.reopen = fixtureRoute
			must(t, l.CaptureMarker(context.Background()))
			if !leftover {
				must(t, os.Remove(running))
			}
			if _, err := l.ObserveUpdateQuit(context.Background()); err == nil {
				t.Fatal("absence was not observed")
			}
			if err := l.WaitExit(context.Background(), time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			note, err := l.ObserveUpdateQuit(context.Background())
			if err != nil || note != "predecessor_drain_unconfirmed" {
				t.Fatal(note, err)
			}
			must(t, l.CheckUpdateStopped(context.Background()))
		})
	}
}

// Simulate startup publishing a new generation after the observed predecessor
// exits but before the helper acquires promotion. No process or app is launched.
func TestUpdateQuitRejectsSuccessorMarkerAfterPredecessorExit(t *testing.T) {
	for _, kind := range []string{"pid", "birth", "started", "malformed", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			running := filepath.Join(f.statePath, "running.json")
			marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
			must(t, os.WriteFile(running, []byte(marker), 0600))
			l, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, &liveBoundWaiter{}, time.Now().Add(time.Minute))
			must(t, err)
			l.route.reopen = fixtureRoute
			must(t, l.CaptureMarker(context.Background()))
			must(t, l.WaitExit(context.Background(), time.Now().Add(time.Second)))
			must(t, l.CheckUpdateStopped(context.Background()))
			replacement := marker
			switch kind {
			case "pid":
				replacement = strings.Replace(marker, `"pid":42`, `"pid":43`, 1)
			case "birth":
				replacement = strings.Replace(marker, "12:00:00 2026", "12:00:01 2026", 1)
			case "started":
				replacement = strings.Replace(marker, "12:00:00.000Z", "12:00:01.000Z", 1)
			case "malformed":
				replacement = `{}`
			case "symlink":
				must(t, os.Remove(running))
				must(t, os.Symlink("missing", running))
			}
			if kind != "symlink" {
				must(t, os.WriteFile(running, []byte(replacement), 0600))
			}
			if _, err := l.ObserveUpdateQuit(context.Background()); err == nil {
				t.Fatal("a successor or unreadable marker was treated as a drain note")
			}
			if err := l.CheckUpdateStopped(context.Background()); err == nil {
				t.Fatal("effect fence accepted a successor or unreadable marker")
			}
		})
	}
}

// A wait that ended unknown leaves the predecessor unproven until the kernel's
// absence answer arrives; only then is the Quit observation open.
func TestAwaitAbsentProvesExitAfterAnUnknownWait(t *testing.T) {
	for _, gone := range []bool{true, false} {
		t.Run(fmt.Sprint(gone), func(t *testing.T) {
			f := newFixture(t)
			running := filepath.Join(f.statePath, "running.json")
			marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
			must(t, os.WriteFile(running, []byte(marker), 0600))
			waiter := &liveBoundWaiter{waitErr: ErrProcessUnknown}
			if !gone {
				waiter.absentErr = ErrProcessUnknown
			}
			l, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, waiter, time.Now().Add(time.Minute))
			must(t, err)
			l.route.reopen = fixtureRoute
			if err := l.AwaitAbsent(context.Background(), time.Now().Add(time.Second)); err == nil || waiter.awaits != 0 {
				t.Fatal("an uncaptured predecessor was awaited")
			}
			must(t, l.CaptureMarker(context.Background()))
			if err := l.WaitExit(context.Background(), time.Now().Add(time.Second)); err == nil {
				t.Fatal("unknown wait succeeded")
			}
			must(t, os.Remove(running))
			err = l.AwaitAbsent(context.Background(), time.Now().Add(time.Second))
			_, observed := l.ObserveUpdateQuit(context.Background())
			if (err == nil) != gone || (observed == nil) != gone || waiter.awaits != 1 {
				t.Fatal(err, observed, waiter.awaits)
			}
		})
	}
}

// The marker's writer read its start before the owner changed zone; the request
// reads it in the zone the machine is in now.
func TestLiveRecordKnowsItsWriterAfterAZoneChange(t *testing.T) {
	const layout = "Mon Jan _2 15:04:05 2006"
	started := time.Date(2026, 12, 20, 11, 42, 6, 0, time.UTC)
	_, offset := started.In(time.Local).Zone()
	written := offset + 3*3600
	if written > 14*3600 {
		written = offset - 3*3600
	}
	recorded := started.In(time.FixedZone("", written)).Format(layout)
	wire := []byte(fmt.Sprintf(`{"schema":1,"pid":42,"startedAt":"2026-12-20T11:42:07.512Z","bootTime":null,"processStart":%q}`, recorded))
	if _, _, err := liveMarker(wire, 42, started.In(time.Local).Format(layout)); err != nil {
		t.Fatal("the writer was refused", err)
	}
	if _, _, err := liveMarker(wire, 42, started.Add(time.Second).In(time.Local).Format(layout)); err != errRunMarkerMismatch {
		t.Fatal("another process was accepted", err)
	}
}

// Disposable profile records and a symbolic process observer; this does not
// exercise a real desktop, process lifetime, or production profile.
func TestLiveClosure(t *testing.T) {
	for _, scenario := range []string{"stable", "no-capture", "no-confirm", "await-only", "unknown-wait-then-await", "invalid-quit", "present", "unknown", "observer-error", "changed-quit", "marker-reappears"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			running := filepath.Join(f.statePath, "running.json")
			marker := `{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}`
			must(t, os.WriteFile(running, []byte(marker), 0600))
			waiter := &liveBoundWaiter{}
			if scenario == "unknown-wait-then-await" {
				waiter.waitErr = ErrProcessUnknown
			}
			l, err := NewLive(f.homePath, f.home, f.state, f.v.expected.StateIdentity, 42, f.v.expected.ProcessStart, waiter, time.Now().Add(time.Minute))
			must(t, err)
			l.route.reopen, l.route.now = fixtureRoute, f.v.now
			if scenario != "no-capture" {
				must(t, l.CaptureMarker(context.Background()))
				if scenario != "no-confirm" && scenario != "await-only" {
					must(t, l.ConfirmIdentity(context.Background()))
				}
				must(t, os.Remove(running))
				if scenario == "await-only" || scenario == "unknown-wait-then-await" {
					if scenario == "unknown-wait-then-await" {
						wantCode(t, l.WaitExit(context.Background(), time.Now().Add(time.Second)), ErrProcessUnknown)
					}
					must(t, l.AwaitAbsent(context.Background(), time.Now().Add(time.Second)))
				} else {
					must(t, l.WaitExit(context.Background(), time.Now().Add(time.Second)))
				}
			} else {
				must(t, os.Remove(running))
			}
			if scenario == "invalid-quit" {
				f.writeQuit(`{"schema":1,"at":"2026-10-15T12:00:01Z","drained":false,"unconfirmed":[]}`)
			}
			calls := 0
			observer := observerFunc(func(_ context.Context, pid int, start string) (ProcessState, error) {
				calls++
				if pid != 42 || start != f.v.expected.ProcessStart {
					t.Errorf("observed wrong original process: %d %q", pid, start)
				}
				switch scenario {
				case "present":
					return ProcessPresent, nil
				case "unknown":
					return ProcessUnknown, nil
				case "observer-error":
					return ProcessAbsent, errors.New("observation failed")
				case "changed-quit":
					f.writeQuit(goodQuit + "\n")
				case "marker-reappears":
					must(t, os.WriteFile(running, []byte(marker), 0600))
				}
				return ProcessAbsent, nil
			})
			proof, err := l.Closure(context.Background(), observer)
			if scenario != "stable" {
				if err == nil || proof != (updater.Closure{}) {
					t.Fatalf("%s: returned evidence after refusal: %#v, %v", scenario, proof, err)
				}
			} else {
				if err != nil || proof.Desktop.PID != 42 || proof.Desktop.ProcessStart != f.v.expected.ProcessStart || !proof.MarkerAbsent || !proof.Drained || !proof.ProcessGone || proof.Receipt.Kind != "confirmed_closed" || proof.Receipt.LastQuitSHA256 != digest(goodQuit) || proof.Receipt.StartedAt != "2026-10-15T12:00:00.000Z" || proof.Receipt.StateIdentity.Device != f.v.expected.StateIdentity.Device || proof.Receipt.StateIdentity.Inode != f.v.expected.StateIdentity.Inode {
					t.Fatalf("wrong closure: %#v, %v", proof, err)
				}
				again, err := l.Closure(context.Background(), observer)
				if err != nil || again != proof || calls != 2 {
					t.Fatalf("recheck did not independently preserve evidence: %#v, %v, calls=%d", again, err, calls)
				}
			}
			f.assertCustody()
		})
	}
}

// Running only reads: whom the marker names and which receipt was there before.
func TestRunningNamesTheMarkedDesktop(t *testing.T) {
	marker := `{"schema":1,"pid":42,"startedAt":"2026-10-18T00:00:00.000Z","bootTime":null,"processStart":"birth"}`
	for _, tc := range []struct {
		name, marker string
		quit         bool
		mode         os.FileMode
		pid          int
		receipt      string
		refused      bool
	}{
		{name: "closed", quit: true, mode: 0600},
		{name: "running", marker: marker, quit: true, mode: 0600, pid: 42, receipt: digest(goodQuit)},
		{name: "first run", marker: marker, mode: 0600, pid: 42},
		{name: "no process", marker: `{"schema":1,"pid":1}`, mode: 0600, refused: true},
		{name: "no JSON", marker: `running`, mode: 0600, refused: true},
		{name: "open to others", marker: marker, mode: 0644, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if !tc.quit {
				if err := os.Remove(filepath.Join(f.statePath, "last-quit.json")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.marker != "" {
				if err := os.WriteFile(filepath.Join(f.statePath, "running.json"), []byte(tc.marker), tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			pid, receipt, err := Running(t.Context(), f.state)
			if pid != tc.pid || receipt != tc.receipt || (err != nil) != tc.refused {
				t.Fatal(pid, receipt, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, _, err := Running(ctx, f.state); err == nil {
				t.Fatal("cancelled read accepted")
			}
		})
	}
	if _, _, err := Running(t.Context(), nil); err == nil {
		t.Fatal("read without a profile")
	}
}
