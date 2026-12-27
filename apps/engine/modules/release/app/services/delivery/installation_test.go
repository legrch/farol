package delivery

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// siteFake is a home without files. A step named in fails answers its code, once
// it was reached as often as its number says.
type siteFake struct {
	live    bool
	events  []string
	fails   map[string]delivery.Code
	signals int
	closure updater.Closure
	on      func(string)
}

func (s *siteFake) step(name string) error {
	count := 1
	for _, event := range s.events {
		if event == name {
			count++
		}
	}
	s.events = append(s.events, name)
	if s.on != nil {
		s.on(name)
	}
	if count == 2 {
		name += " again"
	}
	if code, ok := s.fails[name]; ok {
		return delivery.Refuse(code)
	}
	return nil
}

func (s *siteFake) Pending(context.Context) error  { return s.step("pending") }
func (s *siteFake) Selected(context.Context) error { return s.step("selected") }
func (s *siteFake) Desktop(context.Context) (*updater.QuitRequest, error) {
	if err := s.step("desktop"); err != nil || !s.live {
		return nil, err
	}
	return &updater.QuitRequest{PromotionHeld: true, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, StartedAt: "at", PreviousReceipt: "earlier"}, nil
}

func (s *siteFake) Quit(_ context.Context, _ time.Time, permit func() bool) (updater.Closure, error) {
	if err := s.step("confirm"); err != nil {
		return updater.Closure{}, err
	}
	if !permit() {
		return updater.Closure{}, delivery.Refuse(delivery.PreflightExpired)
	}
	s.signals++
	if err := s.step("exit"); err != nil {
		return updater.Closure{}, err
	}
	if s.closure != (updater.Closure{}) {
		return s.closure, nil
	}
	return siteClosure(sixtyFour), nil
}

func siteClosure(receipt string) updater.Closure {
	return updater.Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: receipt, StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, ProcessGone: true, Drained: true, MarkerAbsent: true}
}

// An exclusion that was left behind is no refusal, whatever the reason was.
func TestInstallationWithAnUnaccountedExclusionIsUnknown(t *testing.T) {
	for _, reason := range []error{nil, delivery.Refuse(delivery.WorkPending)} {
		_, err := Installation{Now: time.Now, WithOwner: func(_ context.Context, session *updater.ClosedCommand, _ func(context.Context, client.ClosedSite) (time.Time, error), _ func(context.Context, LocalUpdate) error) error {
			session.Unaccount()
			return errors.Join(errors.New("left behind"), reason)
		}}.Run(t.Context(), ApplyCommand{Session: updater.RequestClosedUpdate(), Source: before, Path: "/archive", Manifest: []byte(readyManifest)})
		var failure *delivery.Failure
		if !errors.As(err, &failure) || !failure.Unknown {
			t.Fatal(err)
		}
	}
}

func TestInstallationPreparesInOneOrder(t *testing.T) {
	closed := []string{"pending", "desktop", "report prepared", "selected", "pending"}
	live := append(slices.Clone(closed), "report quitting", "confirm", "exit")
	stale := siteClosure("earlier")
	for _, tc := range []struct {
		name    string
		live    bool
		fails   map[string]delivery.Code
		closure updater.Closure
		late    string // the clock passes every limit at this event
		claim   delivery.Code
		events  []string
		code    delivery.Code
		unknown bool
	}{
		{name: "closed", events: append(slices.Clone(closed), "claim", "report installing")},
		{name: "live", live: true, events: append(slices.Clone(live), "claim", "report installing")},
		{name: "an operation is pending", live: true, fails: map[string]delivery.Code{"pending": delivery.OperationPending}, events: closed[:1], code: delivery.OperationPending},
		{name: "work is open", live: true, fails: map[string]delivery.Code{"pending": delivery.WorkPending}, events: closed[:1], code: delivery.WorkPending},
		{name: "a stale marker", live: true, fails: map[string]delivery.Code{"desktop": delivery.DesktopUnconfirmed}, events: closed[:2], code: delivery.DesktopUnconfirmed},
		{name: "the archive was replaced", live: true, fails: map[string]delivery.Code{"selected": delivery.ArchiveChanged}, events: closed[:4], code: delivery.ArchiveChanged},
		{name: "an operation began", live: true, fails: map[string]delivery.Code{"pending again": delivery.OperationPending}, events: closed, code: delivery.OperationPending},
		{name: "the preflight took too long", live: true, late: "selected", events: closed, code: delivery.PreflightExpired},
		{name: "the last check took too long", live: true, late: "confirm", events: live[:7], code: delivery.PreflightExpired},
		{name: "the desktop changed", live: true, fails: map[string]delivery.Code{"confirm": delivery.DesktopChanged}, events: live[:7], code: delivery.DesktopChanged},
		{name: "the desktop stays", live: true, fails: map[string]delivery.Code{"exit": delivery.ExitUnconfirmed}, events: live, code: delivery.ExitUnconfirmed, unknown: true},
		{name: "the receipt is the old one", live: true, closure: stale, events: live, code: delivery.QuitUnconfirmed, unknown: true},
		{name: "the closure came too late", live: true, late: "exit", events: live, code: delivery.QuitUnconfirmed, unknown: true},
		{name: "the profile is held", claim: delivery.ProfileBusy, events: append(slices.Clone(closed), "claim"), code: delivery.ProfileBusy},
		{name: "the profile is held after the Quit", live: true, claim: delivery.ProfileBusy, events: append(slices.Clone(live), "claim"), code: delivery.ProfileBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1000, 0)
			site := &siteFake{live: tc.live, fails: tc.fails, closure: tc.closure}
			site.on = func(name string) {
				if name == tc.late {
					now = now.Add(max(updater.PreflightBudget, updater.QuitWait))
				}
			}
			session := updater.RequestClosedUpdate()
			copy := *session
			var until time.Time
			installation := Installation{Now: func() time.Time { return now }, WithOwner: func(ctx context.Context, _ *updater.ClosedCommand, prepare func(context.Context, client.ClosedSite) (time.Time, error), run func(context.Context, LocalUpdate) error) (err error) {
				if until, err = prepare(ctx, site); err != nil {
					return err
				}
				if _, again := prepare(ctx, site); again == nil {
					t.Error("prepared twice")
				}
				_ = site.step("claim")
				if tc.claim != "" {
					return delivery.Refuse(tc.claim)
				}
				return run(ctx, LocalUpdate{})
			}}
			got, err := installation.Run(t.Context(), ApplyCommand{Session: session, Source: before, Path: "/archive", Manifest: []byte(readyManifest),
				Report: func(stage updater.Stage) { _ = site.step("report " + string(stage)) }})
			events, code := tc.events, tc.code
			if code == "" {
				// A second preparation spends the invocation, so nothing is installed.
				events, code = events[:len(events)-1], delivery.SupervisorFailed
			}
			var failure *delivery.Failure
			if got != nil || !errors.As(err, &failure) || failure.Code != code || failure.Unknown != tc.unknown {
				t.Fatalf("got %+v, %+v; want %s, unknown %v", got, err, code, tc.unknown)
			}
			if !slices.Equal(site.events, events) {
				t.Fatalf("events %v, want %v", site.events, events)
			}
			want := 0
			if slices.Contains(events, "exit") {
				want = 1
			}
			if site.signals != want {
				t.Fatalf("%d signals, want %d", site.signals, want)
			}
			var last time.Time
			if tc.live {
				last = now.Add(updater.QuitWait)
			}
			if slices.Contains(events, "claim") && !until.Equal(last) {
				t.Fatal("claims until", until)
			}
			if again, err := installation.Run(t.Context(), ApplyCommand{Session: &copy, Source: before, Path: "/archive", Manifest: []byte(readyManifest)}); again != nil || err == nil || len(site.events) != len(events) {
				t.Fatal("the command was spent twice")
			}
		})
	}
}

func TestInstallationNeedsACompleteRequest(t *testing.T) {
	for name, change := range map[string]func(*Installation, *ApplyCommand){
		"no owner":         func(i *Installation, _ *ApplyCommand) { i.WithOwner = nil },
		"no clock":         func(i *Installation, _ *ApplyCommand) { i.Now = nil },
		"no source":        func(_ *Installation, c *ApplyCommand) { c.Source = release.Build{} },
		"no archive":       func(_ *Installation, c *ApplyCommand) { c.Path = "" },
		"a large manifest": func(_ *Installation, c *ApplyCommand) { c.Manifest = make([]byte, 16385) },
		"no command":       func(_ *Installation, c *ApplyCommand) { c.Session = nil },
	} {
		opened := false
		i := Installation{Now: time.Now, WithOwner: func(context.Context, *updater.ClosedCommand, func(context.Context, client.ClosedSite) (time.Time, error), func(context.Context, LocalUpdate) error) error {
			opened = true
			return nil
		}}
		cmd := ApplyCommand{Session: updater.RequestClosedUpdate(), Source: before, Path: "/archive", Manifest: []byte(readyManifest)}
		change(&i, &cmd)
		if got, err := i.Run(t.Context(), cmd); got != nil || err == nil || opened {
			t.Error(name, got, err, opened)
		}
	}
}

func TestFailureSaysTheMostSpecificCode(t *testing.T) {
	generic, unavailable := delivery.Uncertain(settled.PreparationUnknown), delivery.Uncertain(settled.Unavailable)
	for _, tc := range []struct {
		err       error
		unsettled bool
		want      delivery.Code
	}{
		{errors.Join(generic, errors.Join(unavailable, delivery.Refuse(delivery.NoRoom)), delivery.Refuse(delivery.WorkPending)), true, delivery.NoRoom},
		{errors.Join(generic, errors.New("/Users/somebody")), true, settled.PreparationUnknown},
		{errors.New("/Users/somebody"), false, delivery.SupervisorFailed},
		{nil, false, delivery.SupervisorFailed},
	} {
		if got := settledAs(tc.err, tc.unsettled); got.Code != tc.want || got.Unknown != tc.unsettled {
			t.Errorf("%v: %+v, want %s", tc.err, got, tc.want)
		}
	}
}
