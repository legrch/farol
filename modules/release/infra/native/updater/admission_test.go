package updater

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/ports/client"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
	"github.com/legrch/farol/modules/release/infra/native/handoff"
	"github.com/legrch/farol/modules/release/infra/native/lock"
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
