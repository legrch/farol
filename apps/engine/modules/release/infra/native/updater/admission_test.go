package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"golang.org/x/sys/unix"
)

func TestClosedHelperDeterministicProcessMapping(t *testing.T) {
	cause := errors.New("private-process-observation")
	for _, tc := range []struct {
		v      client.ProcessObservation
		err    error
		want   handoff.ProcessState
		failed bool
	}{
		{client.ProcessObservation{Presence: client.ProcessAbsent}, nil, handoff.ProcessAbsent, false},
		{client.ProcessObservation{Presence: client.ProcessAbsent, Start: "invalid"}, nil, handoff.ProcessUnknown, true},
		{client.ProcessObservation{Presence: client.ProcessPresent, Start: "original birth"}, nil, handoff.ProcessPresent, false},
		{client.ProcessObservation{Presence: client.ProcessPresent, Start: "reused birth"}, nil, handoff.ProcessPresent, false},
		{client.ProcessObservation{Presence: client.ProcessPresent}, nil, handoff.ProcessUnknown, true},
		{client.ProcessObservation{Presence: client.ProcessUnknown}, nil, handoff.ProcessUnknown, true},
		{client.ProcessObservation{Presence: client.ProcessAbsent}, cause, handoff.ProcessUnknown, true},
	} {
		got, err := processResult(tc.v, tc.err)
		if got != tc.want || (err != nil) != tc.failed {
			t.Fatal("process classification changed")
		}
		if tc.err != nil && !errors.Is(err, tc.err) {
			t.Fatal("process cause lost")
		}
	}
}

// Private symbolic callbacks exercise cleanup order and error retention only.
// The original probe owns actual native Wait/stream qualification.
func TestClosedHelperCloseRetainsOriginalJoinBeforeUpdateRelease(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed-%t", failed), func(t *testing.T) {
			entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
			joinedCause, closeCause := errors.New("private joined cause"), errors.New("private close cause")
			returned := make(chan error, 1)
			go func() {
				returned <- closeClosedOwners(func() error {
					close(entered)
					<-release
					if failed {
						return joinedCause
					}
					return nil
				}, func() error {
					close(closed)
					if failed {
						return closeCause
					}
					return nil
				})
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("original join not entered")
			}
			select {
			case <-closed:
				t.Fatal("update released before original join")
			default:
			}
			select {
			case <-returned:
				t.Fatal("scope returned before original join")
			default:
			}
			close(release)
			select {
			case err := <-returned:
				if failed {
					if !errors.Is(err, joinedCause) || !errors.Is(err, closeCause) {
						t.Fatal("cleanup lost original causes")
					}
					if strings.Contains(err.Error(), "private") {
						t.Fatal("private native cause exposed")
					}
				} else if err != nil {
					t.Fatal("clean cleanup refused", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("original join return not observed")
			}
			select {
			case <-closed:
			default:
				t.Fatal("remaining update owner not attempted")
			}
		})
	}
}

func TestClosedHelperCloseAbsentOwnersAndSingleFailures(t *testing.T) {
	if err := closeClosedOwners(nil, nil); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("private single cleanup cause")
	for _, join := range []bool{false, true} {
		calls := 0
		failure := func() error { calls++; return cause }
		var err error
		if join {
			err = closeClosedOwners(failure, nil)
		} else {
			err = closeClosedOwners(nil, failure)
		}
		if calls != 1 || !errors.Is(err, cause) {
			t.Fatal("single cleanup cause lost or repeated", calls, err)
		}
	}
}

func TestLiveHelperCloseOwnersJoinsBeforeReleasing(t *testing.T) {
	var order []string
	step := func(name string, e error) func() error {
		return func() error { order = append(order, name); return e }
	}
	boom := errors.New("join")
	err := closeLiveOwners(step("join", boom), step("promotion", nil), step("update", nil))
	if !reflect.DeepEqual(order, []string{"join", "promotion", "update"}) {
		t.Fatalf("order %v", order)
	}
	failureCheck(t, err, boom)
	if closeLiveOwners(nil, nil, nil) != nil {
		t.Fatal("absent owners failed")
	}
}

func failureCheck(t *testing.T, err error, causes ...error) {
	t.Helper()
	if err == nil {
		t.Fatal("accepted refused/unknown operation")
	}
	if err.Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatalf("outer text escaped: %q", err)
	}
	for _, e := range causes {
		if !errors.Is(err, e) {
			t.Fatalf("lost cause %T", e)
		}
	}
}

func certain(t *testing.T, err error) {
	t.Helper()
	var f *updaterdomain.Failure
	if !errors.As(err, &f) || f.Uncertain() {
		t.Fatalf("not a certain refusal: %#v", err)
	}
}

// Only the live admission carries a Quit note for the runtime; the closed one
// has none to give.
func TestOnlyTheLiveAdmissionCarriesAQuitNote(t *testing.T) {
	type noted interface{ QuitNote() string }
	if note, ok := any(&liveAdmission{quitNote: "predecessor_drain_unconfirmed"}).(noted); !ok || note.QuitNote() != "predecessor_drain_unconfirmed" {
		t.Fatal("the live admission lost its Quit note")
	}
	if _, ok := any(&closedAdmission{}).(noted); ok {
		t.Fatal("the closed admission carries a Quit note")
	}
}

// Each live step runs once, in order: the marker is captured once, identity,
// wait and Quit need the captured marker, and a second update or promotion
// owner is refused. Refusals touch no native owner.
func TestLiveAdmissionStepsRunInOrderOnce(t *testing.T) {
	ctx := context.Background()
	fresh := &liveAdmission{}
	certain(t, fresh.Confirm(ctx))
	certain(t, fresh.Wait(ctx, time.Now().Add(time.Second)))
	certain(t, fresh.Quit(ctx))
	marked := &liveAdmission{}
	marked.phase.Store(phaseMarked)
	certain(t, marked.Capture(ctx))
	quit := &liveAdmission{}
	quit.phase.Store(phaseQuit)
	certain(t, quit.Capture(ctx))
	certain(t, quit.Confirm(ctx))
	certain(t, quit.Wait(ctx, time.Now().Add(time.Second)))
	certain(t, quit.Quit(ctx))
	held := &liveAdmission{update: &lock.Lease{}}
	certain(t, held.AcquireUpdate(ctx))
	promoted := &liveAdmission{promotion: &lock.Lease{}}
	promoted.phase.Store(phaseMarked)
	certain(t, promoted.Quit(ctx))
	closed := &closedAdmission{update: &lock.Lease{}}
	certain(t, closed.AcquireUpdate(ctx))
}

// The closed process observer answers only for the exact original process.
func TestClosedProcessObserverRefusesAnyOtherProcess(t *testing.T) {
	p := process{pid: 10, start: "birth", until: time.Now().Add(time.Second)}
	for _, c := range []struct {
		pid   int
		start string
	}{{10, "birth"}, {11, "birth"}, {10, "other"}} {
		state, err := p.Observe(context.Background(), c.pid, c.start)
		if state != handoff.ProcessUnknown {
			t.Fatal("unprobed process classified", state)
		}
		certain(t, err)
	}
}

// quitPredecessor scripts what Quit asks of the handoff owner. The promotion
// lease beside it is the real kernel lock on a disposable state directory.
type quitPredecessor struct {
	predecessor
	ran      error
	observed int
}

func (p *quitPredecessor) AwaitAbsent(context.Context, time.Time) error { return p.ran }

func (p *quitPredecessor) CheckUpdateStopped(context.Context) error { return p.ran }

func (p *quitPredecessor) ObserveUpdateQuit(context.Context) (string, error) {
	p.observed++
	return "", p.ran
}

func borrowedState(t *testing.T, path string) (*os.File, route.Identity) {
	t.Helper()
	state, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { state.Close() })
	var s unix.Stat_t
	if err := unix.Fstat(int(state.Fd()), &s); err != nil {
		t.Fatal(err)
	}
	return state, route.Identity{Device: strconv.FormatUint(uint64(s.Dev), 10), Inode: strconv.FormatUint(s.Ino, 10)}
}

// holdPromotion takes the lease as a launch does; release is idempotent.
func holdPromotion(t *testing.T, state string) (release func()) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(state, "promotion.lease"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { file.Close() }
}

// waitingAdmission is a live admission whose predecessor has already exited.
func waitingAdmission(t *testing.T, bound time.Duration) (*liveAdmission, *quitPredecessor, string) {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	state, identity := borrowedState(t, path)
	stopped := &quitPredecessor{}
	a := &liveAdmission{files: route.Files{State: state, StateIdentity: identity}, until: time.Now().Add(bound), live: stopped}
	a.phase.Store(phaseMarked)
	t.Cleanup(func() {
		if a.promotion != nil {
			a.promotion.Close()
		}
	})
	return a, stopped, path
}

func leaseCode(err error) string {
	var failure *lock.Failure
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

// A launch in the window after the old app exits holds the lease while it
// hashes the app, then refuses itself. The helper must not give up to it.
func TestLiveQuitAsksAgainWhileALaunchHoldsPromotion(t *testing.T) {
	a, stopped, state := waitingAdmission(t, time.Minute)
	log, operation := helperLogDirectory(t)
	a.files.Operation = operation
	timer := time.AfterFunc(600*time.Millisecond, holdPromotion(t, state))
	defer timer.Stop()
	if err := a.Quit(context.Background()); err != nil {
		t.Fatal("a lease held for a moment lost the update", err)
	}
	if a.promotion == nil || a.phase.Load() != phaseQuit || stopped.observed != 1 {
		t.Fatal("the released lease was not taken", a.phase.Load(), stopped.observed)
	}
	// Asked more than once, logged once.
	if records := helperLogRecords(t, log); !reflect.DeepEqual(records, []string{"waiting_for_promotion:owner_lease_held"}) {
		t.Fatal("the wait was not logged once", records)
	}
}

func TestLiveQuitRefusesAPromotionLeaseHeldToTheDeadline(t *testing.T) {
	a, stopped, state := waitingAdmission(t, time.Second)
	holdPromotion(t, state)
	started := time.Now()
	err := a.Quit(context.Background())
	if leaseCode(err) != "owner_lease_held" {
		t.Fatal("held lease refusal changed", err)
	}
	if waited := time.Since(started); waited < 500*time.Millisecond || waited > 10*time.Second {
		t.Fatal("the lease was not asked for up to the deadline", waited)
	}
	if a.promotion != nil || a.phase.Load() != phaseMarked || stopped.observed != 0 {
		t.Fatal("a refused wait kept custody")
	}
}

func TestLiveQuitStopsWaitingForAnAppThatWentOnToRun(t *testing.T) {
	a, stopped, state := waitingAdmission(t, time.Minute)
	holdPromotion(t, state)
	stopped.ran = handoff.ErrRunningMarker
	started := time.Now()
	if err := a.Quit(context.Background()); !errors.Is(err, handoff.ErrRunningMarker) {
		t.Fatal("a running app did not end the wait", err)
	}
	if time.Since(started) > 10*time.Second || a.promotion != nil || stopped.observed != 0 {
		t.Fatal("the helper went on beside a running app")
	}
}

func TestLiveQuitCancellationEndsTheLeaseWait(t *testing.T) {
	a, _, state := waitingAdmission(t, time.Minute)
	holdPromotion(t, state)
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(600*time.Millisecond, cancel)
	defer timer.Stop()
	started := time.Now()
	if err := a.Quit(ctx); !errors.Is(err, context.Canceled) || a.promotion != nil {
		t.Fatal("canceled wait went on", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatal("cancellation did not end the wait")
	}
}

// Only "held" is asked again: every other refusal is final at once.
func TestLiveQuitDoesNotAskAgainAfterAnotherRefusal(t *testing.T) {
	a, stopped, _ := waitingAdmission(t, time.Minute)
	stopped.ran = handoff.ErrRunningMarker
	if err := a.Quit(context.Background()); leaseCode(err) != "owner_lease_type" {
		t.Fatal("a missing lease file was not refused as itself", err)
	}
}

type exitedWaiter struct{}

func (exitedWaiter) ConfirmIdentity(context.Context, time.Time) error { return nil }
func (exitedWaiter) WaitExit(context.Context, time.Time) error        { return nil }
func (exitedWaiter) AwaitAbsence(context.Context, time.Time) error    { return nil }

// The real marker owner beside the real lease: a refused launch leaves the
// running marker alone and the helper takes the lease after it; a launch that
// went on to run has published its own marker and ends the wait. Root-scheduled
// because route opening walks the physical home.
func TestLiveQuitNativeAfterALaunchInTheWindow(t *testing.T) {
	if os.Getenv("FAROL_HELPER_NATIVE") != "1" {
		t.Skip("Root-scheduled physical Live route")
	}
	for _, ran := range []bool{false, true} {
		t.Run(fmt.Sprintf("launched-app-ran-%t", ran), func(t *testing.T) {
			homePath, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(homePath, "Library", "Application Support", "io.github.legrch.farol", "farol-state")
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
			home, _ := borrowedState(t, homePath)
			state, identity := borrowedState(t, path)
			marker := func(pid int) {
				wire := fmt.Sprintf(`{"schema":1,"pid":%d,"startedAt":"2026-10-18T00:00:00.000Z","bootTime":null,"processStart":"birth"}`, pid)
				if err := os.WriteFile(filepath.Join(path, "running.json"), []byte(wire), 0600); err != nil {
					t.Error(err)
				}
			}
			marker(42)
			until := time.Now().Add(time.Minute)
			live, err := handoff.NewLive(homePath, home, state, handoff.Identity(identity), 42, "birth", exitedWaiter{}, until)
			if err != nil {
				t.Fatal(err)
			}
			a := &liveAdmission{files: route.Files{State: state, StateIdentity: identity}, until: until, live: live}
			release := holdPromotion(t, path)
			ctx := context.Background()
			if err := a.Capture(ctx); err != nil {
				t.Fatal(err)
			}
			if err := a.Wait(ctx, until); err != nil {
				t.Fatal(err)
			}
			// The predecessor's confirmed Quit removed its marker.
			if err := os.Remove(filepath.Join(path, "running.json")); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			timer := time.AfterFunc(600*time.Millisecond, func() {
				defer close(done)
				if ran {
					marker(43) // and the launch keeps the lease
					return
				}
				release()
			})
			defer timer.Stop()
			err = a.Quit(ctx)
			<-done
			if ran {
				if !errors.Is(err, handoff.ErrRunningMarker) || a.promotion != nil {
					t.Fatal("the wait went on beside a running app", err)
				}
				return
			}
			if err != nil || a.promotion == nil {
				t.Fatal("a refused launch lost the update", err)
			}
			defer a.promotion.Close()
			if err := a.live.CheckUpdateStopped(ctx); err != nil {
				t.Fatal("custody check refused after the refused launch", err)
			}
		})
	}
}

// Absence may be established only for the captured predecessor, and it is the
// handoff owner's answer.
func TestLiveGoneAsksOnlyForTheMarkedPredecessor(t *testing.T) {
	a, stopped, _ := waitingAdmission(t, time.Minute)
	if err := a.Gone(context.Background(), a.until); err != nil {
		t.Fatal(err)
	}
	stopped.ran = handoff.ErrProcessUnknown
	if err := a.Gone(context.Background(), a.until); err != handoff.ErrProcessUnknown {
		t.Fatal(err)
	}
	stopped.ran = nil
	a.phase.Store(phaseNone)
	if err := a.Gone(context.Background(), a.until); err == nil {
		t.Fatal("an unmarked predecessor was declared gone")
	}
}

// The two admissions contend for the same kernel slot independently of profile.
// Route checks are supplied by a double; physical route qualification is separate.
func TestAdmissionSlotIsSingleAttemptAndRetainedUntilClose(t *testing.T) {
	ctx := context.Background()
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	until := time.Now().Add(time.Minute)
	rechecks := 0
	verify := func(context.Context) error { rechecks++; return nil }
	first := &closedAdmission{}
	second := &liveAdmission{}
	if err := takeSlot(ctx, files, until, &first.slotAttempted, &first.slotFailed, &first.slotOwner, verify, nil); err != nil {
		t.Fatal(err)
	}
	if rechecks != 2 {
		t.Fatalf("route checks = %d", rechecks)
	}
	if err := takeSlot(ctx, files, until, &second.slotAttempted, &second.slotFailed, &second.slotOwner, verify, nil); leaseCode(err) != "update_busy" {
		t.Fatalf("second admission = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := takeSlot(ctx, files, until, &second.slotAttempted, &second.slotFailed, &second.slotOwner, verify, nil); err == nil {
		t.Fatal("retried a refused slot claim")
	}
	fresh := &liveAdmission{}
	if err := takeSlot(ctx, files, until, &fresh.slotAttempted, &fresh.slotFailed, &fresh.slotOwner, verify, nil); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionSlotSurvivesJoinAndCloseSerializes(t *testing.T) {
	ctx := context.Background()
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	until := time.Now().Add(time.Minute)
	verify := func(context.Context) error { return nil }
	entered, release := make(chan struct{}), make(chan struct{})
	a := &closedAdmission{probeJoin: func() error { close(entered); <-release; return nil }}
	if err := takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, verify, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Close() }()
	<-entered
	var attempted, failed bool
	var other *lock.Slot
	if err := takeSlot(ctx, files, until, &attempted, &failed, &other, verify, nil); leaseCode(err) != "update_busy" {
		t.Fatalf("slot released before join: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	certain(t, a.Check(ctx))
	certain(t, a.AcquireUpdate(ctx))
}

func TestAdmissionSlotRetainsOwnershipWhenReverifyFails(t *testing.T) {
	ctx := context.Background()
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	until := time.Now().Add(time.Minute)
	calls := 0
	cause := errors.New("route changed")
	verify := func(context.Context) error {
		calls++
		if calls == 2 {
			return cause
		}
		return nil
	}
	a := &liveAdmission{}
	if err := takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, verify, nil); !errors.Is(err, cause) || a.slotOwner == nil {
		t.Fatalf("lost claim: %v", err)
	}
	if err := takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, func(context.Context) error { return nil }, nil); err == nil {
		t.Fatal("resumed after failed route recheck")
	}
	var attempted, failed bool
	var other *lock.Slot
	if err := takeSlot(ctx, files, until, &attempted, &failed, &other, func(context.Context) error { return nil }, nil); leaseCode(err) != "update_busy" {
		t.Fatalf("claim not retained: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}
