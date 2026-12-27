package updater

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
)

// Synthetic process observations, not native liveness evidence.
type closureProbe struct {
	result           client.ProcessObservation
	observed, joined int
	until            time.Time
	err, cleanup     error
}

func (p *closureProbe) Observe(_ context.Context, until time.Time) (client.ProcessObservation, error) {
	p.observed++
	if until != p.until {
		return client.ProcessObservation{}, errors.New("renewed deadline")
	}
	return p.result, p.err
}

func (p *closureProbe) Join() error  { p.joined++; return p.cleanup }
func (p *closureProbe) Absent() bool { panic("not evidence") }

func TestObserveOfflineBindsTransferredChild(t *testing.T) {
	for _, fault := range []string{"none", "foreign", "reused", "missing", "unknown", "timeout", "join", "marker", "profile", "alive after exit", "malformed absence", "incomplete exchange", "invalid PID"} {
		t.Run(fault, func(t *testing.T) {
			ctx := t.Context()
			child := release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}
			until := time.Now().Add(time.Minute)
			probe := &closureProbe{until: until, result: client.ProcessObservation{Presence: client.ProcessPresent, Start: child.ProcessStart}}
			want := updater.Closure{ProcessGone: true, MarkerAbsent: true, Drained: true}
			var opens, reads, checks int
			v := &observation{helper: watched{until: until, open: func(pid int) (client.UpdaterProbe, error) {
				opens++
				if pid != 45 {
					t.Fatal("wrong process")
				}
				return probe, nil
			}}, closure: func(context.Context, handoff.ProcessObserver) (updater.Closure, error) {
				reads++
				if fault == "marker" && probe.observed > 0 {
					return updater.Closure{}, handoff.ErrRunningMarker
				}
				return want, nil
			}}
			s := &localOwnership{spent: true, exchanging: true, observation: v, checkProfile: func(context.Context) error {
				checks++
				if fault == "profile" && probe.observed > 0 {
					return errors.New("changed profile")
				}
				return nil
			}}
			o := LocalOwners{local: s}
			copy := o
			// Preflight has no helper. The original process becomes mandatory
			// from the first inspection after the durable PID and start records.
			if got, err := o.ObserveOffline(ctx, release.HelperSelfIdentity{}); err != nil || got != want || opens != 0 {
				t.Fatal(got, err)
			}
			s.child = child
			switch fault {
			case "foreign":
				child.PID++
			case "reused":
				probe.result.Start = "replacement"
			case "missing":
				probe.result = client.ProcessObservation{Presence: client.ProcessAbsent}
			case "unknown":
				probe.result = client.ProcessObservation{}
			case "timeout":
				probe.err = context.DeadlineExceeded
			case "join":
				probe.cleanup = errors.New("not joined")
			case "incomplete exchange":
				s.exchanging = false
			case "invalid PID":
				child.PID = 2147483648
				s.child = child
			}
			got, err := o.ObserveOffline(ctx, child)
			if fault == "none" || fault == "alive after exit" || fault == "malformed absence" {
				if err != nil || got != want || opens != 1 {
					t.Fatal(got, err, opens)
				}
				s.transferred, s.exchanging = true, false
				if fault != "alive after exit" {
					probe.result = client.ProcessObservation{Presence: client.ProcessAbsent}
				}
				if fault == "malformed absence" {
					probe.result.Start = child.ProcessStart
				}
				got, err = copy.ObserveOffline(ctx, child)
			}
			if probe.observed != probe.joined || opens > 1 {
				t.Fatal("lost original probe", opens, probe)
			}
			if fault == "none" {
				if err != nil || got != want || opens != 1 || probe.joined != 2 || reads != 3 || checks != 6 {
					t.Fatal(got, err, opens, probe, reads, checks)
				}
				return
			}
			if err == nil || got != (updater.Closure{}) || !v.failed {
				t.Fatal("accepted", got, err)
			}
			if fault == "join" || fault == "timeout" || fault == "marker" || fault == "profile" {
				if probe.joined != 1 {
					t.Fatal("missing probe cleanup")
				}
			}
			seen := reads + checks + probe.observed
			if _, err = copy.ObserveOffline(ctx, s.child); err == nil || o.CheckProfile(ctx) == nil || seen != reads+checks+probe.observed {
				t.Fatal("observation resumed")
			}
		})
	}
}

func TestObserveOfflineFailureStopsLocalOwner(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	entered := false
	err := s.hold(ctx, p, "computer", func(context.Context) error { return nil }, func(ctx context.Context, o *LocalOwners) error {
		entered = true
		o.local.observation = &observation{closure: func(context.Context, handoff.ProcessObserver) (updater.Closure, error) {
			return updater.Closure{}, handoff.ErrQuitChanged
		}}
		if _, err := o.ObserveOffline(ctx, release.HelperSelfIdentity{}); err == nil {
			t.Fatal("accepted changed receipt")
		}
		if _, err := o.LeaseIdentity(ctx); err == nil {
			t.Fatal("continued after losing proof")
		}
		return nil // Even a caller ignoring the error cannot report success.
	})
	if err == nil || !entered || f.closed != 1 {
		t.Fatal(err, entered, f.closed)
	}
}
