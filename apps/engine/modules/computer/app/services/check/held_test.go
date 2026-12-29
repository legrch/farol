package check_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// slotDouble counts the checks which hold it, and may be claimed by a start.
type slotDouble struct {
	mu      sync.Mutex
	held    int
	claimed bool
	// lasting are the checks told where their hold is ended.
	lasting map[*func()]struct{}
	// timers are those of the owner this slot was composed with.
	timers handTimers
}

func (s *slotDouble) Check() (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed {
		return nil, false
	}
	s.held++
	return sync.OnceFunc(func() { s.mu.Lock(); defer s.mu.Unlock(); s.held-- }), true
}
func (s *slotDouble) Send() (func(), bool) { return s.Check() }
func (s *slotDouble) Hold(ended func()) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed {
		return nil, false
	}
	if s.lasting == nil {
		s.lasting = map[*func()]struct{}{}
	}
	s.held++
	hold := &ended
	s.lasting[hold] = struct{}{}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, held := s.lasting[hold]; held {
			delete(s.lasting, hold)
			s.held--
		}
	}, true
}

// end is what an owner's Stop or removal asks of the slot.
func (s *slotDouble) end() {
	s.mu.Lock()
	ended := s.lasting
	s.lasting, s.held = nil, s.held-len(ended)
	s.mu.Unlock()
	for hold := range ended {
		(*hold)()
	}
}
func (s *slotDouble) count() int { s.mu.Lock(); defer s.mu.Unlock(); return s.held }

// handTimers hands each timer and ticker to the test, which alone fires them:
// armed are the idle times of the holds, windows and ticks the settlements' and
// lasts the bounds of their last looks.
type handTimers struct{ armed, windows, ticks, lasts chan chan time.Time }

func newTimers() handTimers {
	return handTimers{armed: make(chan chan time.Time, 64), windows: make(chan chan time.Time, 64), ticks: make(chan chan time.Time, 64),
		lasts: make(chan chan time.Time, 64)}
}

func (c handTimers) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	expire := make(chan time.Time, 1)
	switch after {
	case 90 * time.Second:
		c.windows <- expire
	case 5 * time.Second:
		c.lasts <- expire
	case 5 * time.Minute:
		c.armed <- expire
	default:
		panic("a timer of " + after.String())
	}
	return expire, func() bool { return true }
}
func (c handTimers) Ticker(every time.Duration) (<-chan time.Time, func()) {
	if every != 500*time.Millisecond {
		panic("a ticker of " + every.String())
	}
	tick := make(chan time.Time, 1)
	c.ticks <- tick
	return tick, func() {}
}

// settlement are the timers of the settlement that the last arm started.
func (c handTimers) settlement(t *testing.T) (tick, window chan time.Time) {
	t.Helper()
	select {
	case tick = <-c.ticks:
	default:
		t.Fatal("no settlement ticks")
	}
	return tick, <-c.windows
}

// eventually waits for what a settlement does beside the test.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// settled waits until the check id is settled no longer.
func settled(t *testing.T, owner *checksvc.Owner, id string) checksvc.Observation {
	t.Helper()
	var seen checksvc.Observation
	eventually(t, "still settling", func() bool {
		next, err := owner.Observe(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		seen = next
		return !seen.Settling
	})
	return seen
}

func holding(t *testing.T) (*checksvc.Owner, *checkStoreDouble, *checkNativeDouble, *slotDouble, handTimers) {
	t.Helper()
	store, native, slot, ready, attachments := fixtures(t)
	return configured(t, dependencies(store, native, slot, ready, attachments)), store, native, slot, slot.timers
}

func fixtures(t *testing.T) (*checkStoreDouble, *checkNativeDouble, *slotDouble, *readyDouble, *attachDouble) {
	t.Helper()
	store := &checkStoreDouble{journal: check.Journal{Entries: []check.Entry{}}}
	native := &checkNativeDouble{digest: checkDigest, binding: client.ConnectionCheckBinding{BuildID: checkDigest,
		BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1",
		ChallengeDigest: checkDigest, ProofDigest: checkDigest, ProofWorkspaceID: "work", ProofCurrent: true}}
	slot := &slotDouble{timers: newTimers()}
	return store, native, slot, running(t), &attachDouble{store: store, answer: check.AttachmentRecorded}
}

func dependencies(store *checkStoreDouble, native *checkNativeDouble, slot *slotDouble, ready *readyDouble, attachments *attachDouble) checksvc.Dependencies {
	return checksvc.Dependencies{
		Store: store, Native: native, Digester: scopes,
		Scope: checksvc.Scope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"},
		Slot:  slot, Timers: slot.timers,
		Readiness: checksvc.Readiness{Records: ready, Process: ready, Claims: ready, Recovered: ready, Attachments: attachments, BuildID: "build"},
	}
}

func configured(t *testing.T, d checksvc.Dependencies) *checksvc.Owner {
	t.Helper()
	owner, err := checksvc.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

// step is one call of the desktop, in the order it makes them.
type step struct {
	name string
	call func(context.Context, *checksvc.Owner) error
}

var (
	claiming = step{"claim", func(ctx context.Context, o *checksvc.Owner) error {
		_, _, err := o.Claim(ctx, checkID, checkDigest)
		return err
	}}
	preparing = step{"prepare", func(ctx context.Context, o *checksvc.Owner) error {
		_, _, err := o.Prepare(ctx, checkID, statusSelection())
		return err
	}}
	arming = step{"arm", func(ctx context.Context, o *checksvc.Owner) error {
		_, err := o.Arm(ctx, checkID)
		return err
	}}
	sent = step{"sent", func(ctx context.Context, o *checksvc.Owner) error {
		_, err := o.RecordSend(ctx, checkID)
		return err
	}}
	observing = step{"observe", func(ctx context.Context, o *checksvc.Owner) error {
		_, err := o.Observe(ctx, checkID)
		return err
	}}
	refusing = step{"refuse", func(ctx context.Context, o *checksvc.Owner) error {
		_, err := o.RefuseBeforeDispatch(ctx, checkID)
		return err
	}}
)

// receipt is the tick at which the settlement of the armed check finds it.
func receipt(t *testing.T, slot *slotDouble) step {
	return step{"receipt", func(_ context.Context, o *checksvc.Owner) error {
		tick, _ := slot.timers.settlement(t)
		tick <- time.Time{}
		if seen := settled(t, o, checkID); seen.Entry.Phase != check.Verified {
			return errors.New("not verified: " + string(seen.Entry.Phase))
		}
		return nil
	}}
}

// expiry is the end of the window of the armed check, with no receipt.
func expiry(t *testing.T, native *checkNativeDouble, slot *slotDouble) step {
	return step{"expiry", func(_ context.Context, o *checksvc.Owner) error {
		native.digest = ""
		_, window := slot.timers.settlement(t)
		window <- time.Time{}
		if seen := settled(t, o, checkID); seen.Entry.Phase != check.OutcomeUnknown {
			return errors.New("not unknown: " + string(seen.Entry.Phase))
		}
		return nil
	}}
}

func taken(t *testing.T, owner *checksvc.Owner, steps ...step) {
	t.Helper()
	for _, one := range steps {
		if err := one.call(context.Background(), owner); err != nil {
			t.Fatal(one.name, err)
		}
	}
}

// A check holds the slot from its claim until the call or the settlement which
// ends it.
func TestAConnectionCheckHoldsTheSlotFromItsClaimToItsEnd(t *testing.T) {
	for name, ending := range map[string]func(*testing.T, *checkNativeDouble, *slotDouble) []step{
		"verified": func(t *testing.T, _ *checkNativeDouble, s *slotDouble) []step {
			return []step{claiming, preparing, arming, sent, observing, receipt(t, s)}
		},
		"verified at once": func(t *testing.T, _ *checkNativeDouble, s *slotDouble) []step {
			return []step{claiming, preparing, arming, receipt(t, s)}
		},
		"no receipt in time": func(t *testing.T, n *checkNativeDouble, s *slotDouble) []step {
			return []step{claiming, preparing, arming, expiry(t, n, s)}
		},
		"refused": func(*testing.T, *checkNativeDouble, *slotDouble) []step {
			return []step{claiming, preparing, refusing}
		},
		"refused at once": func(*testing.T, *checkNativeDouble, *slotDouble) []step {
			return []step{claiming, refusing}
		},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, native, slot, _ := holding(t)
			steps := ending(t, native, slot)
			for _, one := range steps[:len(steps)-1] {
				taken(t, owner, one)
				if slot.count() != 1 {
					t.Fatal(one.name, slot.count())
				}
			}
			taken(t, owner, steps[len(steps)-1])
			if slot.count() != 0 {
				t.Fatal("still held", slot.count())
			}
		})
	}
}

// Whatever ends a step short also ends the hold: a failure of an owner it calls,
// a caller who left.
func TestAStepThatFailsEndsTheHold(t *testing.T) {
	left, cancel := context.WithCancel(context.Background())
	cancel()
	for name, row := range map[string]struct {
		before []step
		broken func(*checkNativeDouble)
		last   step
		ctx    context.Context
	}{
		"a preparation the native refuses": {[]step{claiming}, func(n *checkNativeDouble) { n.binding.ChallengeDigest = "" }, preparing, nil},
		"an arm which fails":               {[]step{claiming, preparing}, func(n *checkNativeDouble) { n.armErr = errors.New("synthetic") }, arming, nil},
		"a send not recorded":              {[]step{claiming, preparing, arming}, func(n *checkNativeDouble) { n.sendErr = errors.New("synthetic") }, sent, nil},
		"a caller gone at prepare":         {[]step{claiming}, nil, preparing, left},
		"a caller gone at arm":             {[]step{claiming, preparing}, nil, arming, left},
		"a caller gone at refuse":          {[]step{claiming}, nil, refusing, left},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, native, slot, _ := holding(t)
			taken(t, owner, row.before...)
			if row.broken != nil {
				row.broken(native)
			}
			ctx := row.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			if err := row.last.call(ctx, owner); err == nil || slot.count() != 0 {
				t.Fatal(err, slot.count())
			}
		})
	}
}

// A repeated step of a check which got further is refused by the journal and
// leaves the hold: the Send may be under way.
func TestARepeatedStepLeavesTheHoldOfACheckWhichGotFurther(t *testing.T) {
	for name, row := range map[string]struct {
		taken, again []step
	}{
		"armed": {[]step{claiming, preparing, arming}, []step{preparing, arming, refusing}},
		"sent":  {[]step{claiming, preparing, arming, sent}, []step{preparing, arming, sent, refusing}},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, _, slot, _ := holding(t)
			taken(t, owner, row.taken...)
			for _, one := range row.again {
				if err := one.call(context.Background(), owner); err == nil || slot.count() != 1 {
					t.Fatal(one.name, err, slot.count())
				}
			}
			taken(t, owner, receipt(t, slot))
			if slot.count() != 0 {
				t.Fatal("still held")
			}
		})
	}
}

// The hold is the settlement's once armed: a caller of a Send record who left
// records nothing and ends nothing.
func TestASendRecordWhoseCallerLeftLeavesTheHold(t *testing.T) {
	left, cancel := context.WithCancel(context.Background())
	cancel()
	owner, store, _, slot, _ := holding(t)
	taken(t, owner, claiming, preparing, arming)
	if err := sent.call(left, owner); !errors.Is(err, check.ErrRefused) || slot.count() != 1 || store.entry().Phase != check.DispatchIntent {
		t.Fatal(err, slot.count(), store.entry().Phase)
	}
	taken(t, owner, receipt(t, slot))
}

// Only the claim which began an attempt holds for it. A new one settles the
// earlier attempt for good, so the hold is the new one's and no call about the
// earlier one ends it.
func TestTheHoldIsTheNewestChecks(t *testing.T) {
	owner, store, _, slot, _ := holding(t)
	taken(t, owner, claiming, claiming)
	if slot.count() != 1 {
		t.Fatal("a repeated claim held again", slot.count())
	}
	ctx := context.Background()
	if _, _, err := owner.Claim(ctx, checkID, strings.Repeat("f", 64)); err == nil || slot.count() != 1 {
		t.Fatal("a refused claim moved the hold", err, slot.count())
	}
	if _, first, err := owner.Claim(ctx, checkCall, checkDigest); err != nil || !first || slot.count() != 1 {
		t.Fatal("a second check", first, err, slot.count())
	}
	if !store.of(checkID).Phase.Terminal() {
		t.Fatal("the earlier attempt still runs", store.of(checkID).Phase)
	}
	for _, id := range []string{checkID, "none"} {
		_, _ = owner.RefuseBeforeDispatch(ctx, id)
		if slot.count() != 1 {
			t.Fatal(id, slot.count())
		}
	}
	if _, err := owner.RefuseBeforeDispatch(ctx, checkCall); err != nil || slot.count() != 0 {
		t.Fatal(err, slot.count())
	}
}

// While a start holds the slot no step which leads to a Send is taken; the
// record of what already happened is.
func TestAStartUnderWayRefusesTheStepsBeforeASend(t *testing.T) {
	owner, store, native, slot, _ := holding(t)
	slot.claimed = true
	if err := claiming.call(context.Background(), owner); !errors.Is(err, check.ErrBusy) || len(store.journal.Entries) != 0 {
		t.Fatal(err, store.journal.Entries)
	}
	for _, one := range []step{preparing, arming} {
		if err := one.call(context.Background(), owner); !errors.Is(err, check.ErrBusy) {
			t.Fatal(one.name, err)
		}
	}
	slot.claimed = false
	taken(t, owner, claiming, preparing, arming)
	slot.claimed = true
	taken(t, owner, sent, observing, receipt(t, slot))
	if native.armed != 1 || store.entry().Phase != check.Verified {
		t.Fatal(native.armed, store.entry().Phase)
	}
}

// A Stop that comes while a claim is written finds no hold to end. The claim is
// refused and its attempt settled, so no later step can send for it.
func TestAStopWhileAClaimIsWrittenEndsTheClaim(t *testing.T) {
	owner, store, native, slot, _ := holding(t)
	store.claiming = func() { slot.claimed = true; slot.end() }
	if err := claiming.call(context.Background(), owner); !errors.Is(err, check.ErrRefused) {
		t.Fatal(err)
	}
	if phase := store.entry().Phase; phase != check.RefusedBeforeSend || slot.count() != 0 {
		t.Fatal(phase, slot.count())
	}
	slot.claimed = false
	for _, one := range []step{preparing, arming} {
		if err := one.call(context.Background(), owner); err == nil {
			t.Fatal(one.name, "went on after the Stop")
		}
	}
	if native.armed != 0 {
		t.Fatal("armed a check that a Stop had ended")
	}
}

// A check which the desktop gave up without a call is ended by time, which every
// call of it restarts.
func TestACheckAskedNothingEndsAfterItsIdleTime(t *testing.T) {
	owner, _, _, slot, timers := holding(t)
	taken(t, owner, claiming)
	next := func() chan time.Time {
		t.Helper()
		select {
		case expire := <-timers.armed:
			return expire
		case <-time.After(5 * time.Second):
			t.Fatal("no timer")
			return nil
		}
	}
	first := next()
	taken(t, owner, observing)
	second := next()
	// The timer which the call replaced ends nothing.
	first <- time.Time{}
	if slot.count() != 1 {
		t.Fatal(slot.count())
	}
	second <- time.Time{}
	for deadline := time.Now().Add(5 * time.Second); slot.count() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still held")
		}
	}
}

func TestNewRequiresEveryDependency(t *testing.T) {
	store, native, slot, ready, attachments := fixtures(t)
	all := dependencies(store, native, slot, ready, attachments)
	for name, omit := range map[string]func(*checksvc.Dependencies){
		"Store":                 func(d *checksvc.Dependencies) { d.Store = nil },
		"Native":                func(d *checksvc.Dependencies) { d.Native = nil },
		"Digester":              func(d *checksvc.Dependencies) { d.Digester = nil },
		"Slot":                  func(d *checksvc.Dependencies) { d.Slot = nil },
		"Timers":                func(d *checksvc.Dependencies) { d.Timers = nil },
		"Readiness.Records":     func(d *checksvc.Dependencies) { d.Readiness.Records = nil },
		"Readiness.Process":     func(d *checksvc.Dependencies) { d.Readiness.Process = nil },
		"Readiness.Claims":      func(d *checksvc.Dependencies) { d.Readiness.Claims = nil },
		"Readiness.Recovered":   func(d *checksvc.Dependencies) { d.Readiness.Recovered = nil },
		"Readiness.Attachments": func(d *checksvc.Dependencies) { d.Readiness.Attachments = nil },
		"Scope.ProfileID":       func(d *checksvc.Dependencies) { d.Scope.ProfileID = "" },
		"Scope.OwnerID":         func(d *checksvc.Dependencies) { d.Scope.OwnerID = "" },
		"Scope.ComputerID":      func(d *checksvc.Dependencies) { d.Scope.ComputerID = "" },
		"Readiness.BuildID":     func(d *checksvc.Dependencies) { d.Readiness.BuildID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			d := all
			omit(&d)
			owner, err := checksvc.New(d)
			if (name == "Slot" || name == "Timers") && !errors.Is(err, check.ErrBusy) {
				t.Fatal("missing hold", err)
			}
			if owner != nil || err == nil {
				t.Fatal("accepted incomplete owner", owner, err)
			}
		})
	}
}

// The owner's Stop or removal ends a check for good: what was never armed was
// not sent, and anything later is unknown. No step that leads to a Send is taken
// for it again, and the record of one answers unknown.
func TestAnEndedCheckIsSettledAndNeverSent(t *testing.T) {
	for name, row := range map[string]struct {
		before []step
		phase  check.Phase
	}{
		"claimed":  {[]step{claiming}, check.RefusedBeforeSend},
		"prepared": {[]step{claiming, preparing}, check.RefusedBeforeSend},
		"armed":    {[]step{claiming, preparing, arming}, check.OutcomeUnknown},
		"sent":     {[]step{claiming, preparing, arming, sent}, check.OutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			owner, store, native, slot, _ := holding(t)
			taken(t, owner, row.before...)
			armed := native.armed
			slot.end()
			if slot.count() != 0 || store.entry().Phase != row.phase {
				t.Fatal(slot.count(), store.entry().Phase)
			}
			for _, one := range []step{preparing, arming} {
				if err := one.call(context.Background(), owner); !errors.Is(err, check.ErrRefused) {
					t.Fatal(one.name, err)
				}
			}
			for _, one := range []step{sent} {
				if err := one.call(context.Background(), owner); !errors.Is(err, check.ErrUnknown) || errors.Is(err, check.ErrRefused) {
					t.Fatal(one.name, err)
				}
			}
			if native.armed != armed || slot.count() != 0 || store.entry().Phase != row.phase {
				t.Fatal("it went on", native.armed, slot.count(), store.entry().Phase)
			}
			// The next click is a check of its own.
			if _, first, err := owner.Claim(context.Background(), checkCall, checkDigest); err != nil || !first || slot.count() != 1 {
				t.Fatal(first, err, slot.count())
			}
		})
	}
}

// Ended while the native arms it: the intent stands, so the answer is unknown and
// the desktop has nothing to send.
func TestACheckEndedWhileItIsArmedIsUnknown(t *testing.T) {
	owner, store, native, slot, _ := holding(t)
	taken(t, owner, claiming, preparing)
	native.arming = slot.end
	if err := arming.call(context.Background(), owner); !errors.Is(err, check.ErrUnknown) || errors.Is(err, check.ErrRefused) {
		t.Fatal(err)
	}
	if slot.count() != 0 || store.entry().Phase != check.OutcomeUnknown {
		t.Fatal(slot.count(), store.entry().Phase)
	}
	// The Stop settled it, and the arm does not settle it again.
	if got := store.publications(); !slices.Equal(got, []check.Phase{check.DispatchIntent, check.RefusedBeforeSend, check.OutcomeUnknown}) {
		t.Fatal(got)
	}
}
