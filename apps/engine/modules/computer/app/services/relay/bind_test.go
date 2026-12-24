package relay

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func bindAll(w *world, ctx context.Context) (capability.RelayRoute, error) {
	return w.service().bind(ctx, "operation", w.binding, &admission{w}, []string{"work"}, false)
}

func TestBindRunsInOneOrder(t *testing.T) {
	w := newWorld(t)
	selected, err := bindAll(w, context.Background())
	want := []string{"retiring", "current", "known", "inactive", "narrow", "status", "current", "inactive", "claim", "admit", "status", "current", "guard", "route", "activate"}
	if err != nil || selected == nil || !slices.Equal(w.trace, want) || w.poisoned != 0 || w.effects.held || w.state.held {
		t.Fatal(err, w.trace)
	}
	in := w.admitted[0]
	if in.OwnerID != "owner" || in.SessionID != "session" || in.TaskID != "task" || in.TaskEpoch != 1 || in.AuthorityID != "id" || in.ComputerID != "computer" || in.ComputerGeneration != 3 {
		t.Fatal("admission", in)
	}
	if p := selected.(*route).participant; p.ParticipantID != "participant" || p.Role != authority.Main || p.MutationOwnership != authority.NoOwnership {
		t.Fatal("participant", p)
	}
}

func TestBindRefusesBeforeItsClaim(t *testing.T) {
	refusal := errors.New("chat refused")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, change := range map[string]func(*world){
		"cancelled":         func(*world) {},
		"profile":           func(w *world) { w.binding.ProfileID = "other" },
		"backend":           func(w *world) { w.binding.BackendGeneration = "other" },
		"owner":             func(w *world) { w.binding.OwnerID = "other" },
		"retiring":          func(w *world) { w.retiring = true },
		"withdrawing":       func(w *world) { w.withdrawing = true },
		"turn":              func(w *world) { w.checks = []error{refusal} },
		"unknown":           func(w *world) { w.unknown = true },
		"unpublished":       func(w *world) { w.unpublished = true },
		"active":            func(w *world) { w.inactive = []bool{false} },
		"status":            func(w *world) { w.statusErr = []error{refusal} },
		"absent":            func(w *world) { w.statuses[0].ApprovalPresent = false },
		"revision":          func(w *world) { w.statuses[0].Revision = 2 },
		"generation":        func(w *world) { w.statuses[0].Generation = 4 },
		"expired":           func(w *world) { w.approval.ExpiresAt = w.Now().Add(-time.Second) },
		"turn after status": func(w *world) { w.checks = []error{nil, refusal} },
		"moved fence":       func(w *world) { w.inactive = []bool{true, false} },
		"claim":             func(w *world) { w.claimErr = refusal },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			change(w)
			ctx := context.Background()
			if name == "cancelled" {
				ctx = cancelled
			}
			selected, err := bindAll(w, ctx)
			if selected != nil || err == nil || slices.Contains(w.trace, "admit") || w.poisoned != 0 || w.effects.held {
				t.Fatal(err, w.trace)
			}
			if name != "claim" && slices.Contains(w.trace, "claim") {
				t.Fatal("claimed", w.trace)
			}
		})
	}
	w := newWorld(t)
	if _, err := w.service().bind(context.Background(), "operation", w.binding, nil, []string{"work"}, false); !errors.Is(err, errUnavailable) || !slices.Equal(w.trace, []string{"retiring"}) {
		t.Fatal("absent owner", err, w.trace)
	}
}

func TestBindKeepsAKnownStoreRefusalAndPoisonsAnUnknownOne(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		w := newWorld(t)
		refusal := errors.New("store")
		w.admitErr, w.admitUnknown = refusal, unknown
		selected, err := bindAll(w, context.Background())
		if selected != nil || err != refusal || (w.poisoned == 1) != unknown {
			t.Fatal(unknown, err, w.poisoned)
		}
	}
}

func TestBindLeavesEveryLaterFailureUnknown(t *testing.T) {
	failure := errors.New("later")
	var cancel context.CancelFunc
	for name, change := range map[string]func(*world){
		"crossed":     func(w *world) { w.admitChange = func(p *authority.Participant) { p.ParticipantID = "other" } },
		"cancelled":   func(w *world) { w.admitChange = func(*authority.Participant) { cancel() } },
		"status":      func(w *world) { w.statusErr = []error{nil, failure} },
		"absent":      func(w *world) { w.statuses[1].ApprovalPresent = false },
		"revision":    func(w *world) { w.statuses[1].Revision = 1 },
		"generation":  func(w *world) { w.statuses[1].Generation = 4 },
		"turn":        func(w *world) { w.checks = []error{nil, nil, failure} },
		"guard":       func(w *world) { w.guardErr = failure },
		"route":       func(w *world) { w.routeErr = failure },
		"activation":  func(w *world) { w.activateErr = failure },
		"late cancel": func(w *world) { w.activateErr = nil },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			change(w)
			current, stop := context.WithCancel(context.Background())
			defer stop()
			cancel = stop
			if name == "late cancel" {
				d := w.deps()
				d.Root = cancellingRoot{w, stop}
				s, err := New(d)
				if err != nil {
					t.Fatal(err)
				}
				if selected, err := s.bind(current, "operation", w.binding, &admission{w}, []string{"work"}, false); selected != nil || err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || w.poisoned != 1 {
					t.Fatal(err, w.poisoned)
				}
				return
			}
			selected, err := bindAll(w, current)
			if selected != nil || err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || w.poisoned != 1 {
				t.Fatal(err, w.poisoned, w.trace)
			}
		})
	}
}

func TestBindReadsTheClockWhenUsed(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.clock = fixedClock(w.approval.ExpiresAt.Add(time.Second))
	selected, err := s.bind(context.Background(), "operation", w.binding, &admission{w}, []string{"work"}, false)
	if selected != nil || err == nil || slices.Contains(w.trace, "claim") {
		t.Fatal("the clock of construction was used", err, w.trace)
	}
}

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

// cancellingRoot ends the caller while the fence activates.
type cancellingRoot struct {
	*world
	stop context.CancelFunc
}

func (r cancellingRoot) Activate(fence uint64) error {
	r.stop()
	return r.world.Activate(fence)
}
