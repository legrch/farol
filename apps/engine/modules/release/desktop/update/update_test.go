package update

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The desktop, the clock and the timers here are scripts. They prove the wire,
// the ownership of effects and commands and the ends of the channel, not any
// package, helper or renderer. Time inside a synctest bubble is simulated.

type testClock struct {
	mu     sync.Mutex
	now    int64
	broken bool
}

func (c *testClock) set(now int64, readable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now, c.broken = now, !readable
}

func (c *testClock) Milliseconds() (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now, !c.broken
}

type testTimers struct {
	mu   sync.Mutex
	made []chan time.Time
}

func (s *testTimers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fired := make(chan time.Time, 1)
	s.made = append(s.made, fired)
	return fired, func() bool { return true }
}

func (s *testTimers) all() []chan time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.made)
}

type fixture struct {
	t *testing.T
	// lifetime is the updater behind the methods.
	lifetime *owner.Lifetime
	methods  map[string]envelope.Method
	clock    *testClock
	timers   *testTimers
	// pipe is the context of the connection; hangUp ends both.
	pipe     context.Context
	hangUp   context.CancelFunc
	requests int
	offer    string
}

// present is a launcher that can keep a helper.
type present struct{}

func (present) Available() bool { return true }

func setup(t *testing.T) *fixture {
	clock, timers := &testClock{now: 1_000}, &testTimers{}
	lifetime := owner.NewLifetime(owner.Dependencies{
		Clock: clock, Timers: timers, Gate: &sync.Mutex{}, Keeper: present{}, NewID: envelope.NewID,
	})
	methods := New(lifetime).Methods()
	pipe, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	return &fixture{t: t, lifetime: lifetime, methods: methods, clock: clock, timers: timers, pipe: pipe, hangUp: func() {
		// The server tells the methods and then ends what still runs.
		for _, method := range methods {
			if method.PeerGone != nil {
				method.PeerGone()
			}
		}
		end()
	}}
}

// built reports whether an open made the updater.
func (f *fixture) built() bool {
	_, err := f.lifetime.Opened()
	return err == nil
}

// shutdown is the end of the core.
func (f *fixture) shutdown() error {
	_, err := f.lifetime.Shutdown(context.Background(), owner.ShutdownCommand{})
	return err
}

// bubble runs one test under simulated time and ends it as the core does, which
// must leave no goroutine behind.
func bubble(t *testing.T, run func(*fixture)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		defer func() {
			_ = f.shutdown()
			f.hangUp()
			synctest.Wait()
		}()
		run(f)
	})
}

func every() map[string]any {
	return map[string]any{
		"readAutomatic": true, "writeAutomatic": true, "readOnQuit": true, "writeOnQuit": true, "notice": true,
		"noticeSeen": true, "failureResolved": true, "prepareLocal": true, "applyOnQuit": true,
	}
}

func ported(on ...string) map[string]any {
	out := every()
	for name := range out {
		out[name] = slices.Contains(on, name)
	}
	return out
}

// within is a deadline this far ahead.
func within(after time.Duration) string {
	return strconv.FormatInt(time.Now().Add(after).UnixMilli(), 10)
}

func deadlined(fields map[string]any) map[string]any {
	body := map[string]any{"deadlineMillis": within(14 * time.Second)}
	for name, value := range fields {
		body[name] = value
	}
	return body
}

// request is one request of a method with its operation identity.
func (f *fixture) request(method string, body any) envelope.Request {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	f.requests++
	r := envelope.Request{RequestID: "request-" + strconv.Itoa(f.requests), Body: raw}
	if wire.RequiresOperationID(method) {
		r.OperationID = "operation-" + strconv.Itoa(f.requests)
	}
	return r
}

func (f *fixture) serve(method string, r envelope.Request) envelope.Outcome {
	outcome, err := f.methods[method].Handle(f.pipe, r)
	if err != nil {
		f.t.Errorf("%s: %v", method, err)
		return envelope.Outcome{}
	}
	return *outcome
}

func (f *fixture) call(method string, body any) envelope.Outcome {
	f.t.Helper()
	return f.serve(method, f.request(method, body))
}

// start runs a method that waits and returns once nothing moves any more.
func (f *fixture) start(method string, body any) <-chan envelope.Outcome {
	f.t.Helper()
	r := f.request(method, body)
	out := make(chan envelope.Outcome, 1)
	go func() { out <- f.serve(method, r) }()
	synctest.Wait()
	return out
}

func running(t *testing.T, pending <-chan envelope.Outcome) {
	t.Helper()
	synctest.Wait()
	if len(pending) != 0 {
		t.Fatalf("answered early: %+v", <-pending)
	}
}

func result(t *testing.T, pending <-chan envelope.Outcome) envelope.Outcome {
	t.Helper()
	synctest.Wait()
	select {
	case outcome := <-pending:
		return outcome
	default:
		t.Fatal("not answered")
		return envelope.Outcome{}
	}
}

func is(t *testing.T, outcome envelope.Outcome, status, code string) {
	t.Helper()
	if outcome.Status != status || outcome.Code != code {
		t.Fatalf("answered %s %q %s, want %s %q", outcome.Status, outcome.Code, outcome.Data, status, code)
	}
}

func decode[T any](t *testing.T, outcome envelope.Outcome) T {
	t.Helper()
	is(t, outcome, "ok", "")
	var value T
	if err := json.Unmarshal(outcome.Data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func (f *fixture) state() wire.ReleaseUpdateState {
	f.t.Helper()
	return decode[wire.ReleaseUpdateState](f.t, f.call("release.update.status", map[string]any{}))
}

// poll takes one effect, or nil when a millisecond brings none.
func (f *fixture) poll() *wire.ReleaseUpdateEffect {
	f.t.Helper()
	outcome := f.call("release.update.next", map[string]any{"deadlineMillis": within(time.Millisecond)})
	// A closed or lost service hands out nothing more.
	if outcome.Status == "unavailable" {
		return nil
	}
	effect := decode[wire.ReleaseUpdateNextResult](f.t, outcome).Effect
	if effect != nil && effect.Kind == string(rules.Publish) && effect.View != nil {
		f.offer = value(effect.View.Offer)
	}
	return effect
}

func (f *fixture) take(kind rules.EffectKind) wire.ReleaseUpdateEffect {
	f.t.Helper()
	synctest.Wait()
	effect := f.poll()
	if effect == nil || effect.Kind != string(kind) {
		f.t.Fatalf("took %+v, want %s", effect, kind)
	}
	return *effect
}

func (f *fixture) reply(effect wire.ReleaseUpdateEffect, body map[string]any) envelope.Outcome {
	f.t.Helper()
	return f.call("release.update.answer", map[string]any{"effect": value(effect.Effect), "kind": effect.Kind, "body": body})
}

// answer takes the next effect, which is of this kind, and answers it.
func (f *fixture) answer(kind rules.EffectKind, body map[string]any) wire.ReleaseUpdateEffect {
	f.t.Helper()
	effect := f.take(kind)
	is(f.t, f.reply(effect, body), "ok", "")
	return effect
}

// perform answers every effect until the command does, with the body named for
// its kind, else with done, and then takes what is left.
func (f *fixture) perform(pending <-chan envelope.Outcome, scripted map[string]map[string]any) envelope.Outcome {
	f.t.Helper()
	for range 20 {
		synctest.Wait()
		effect := f.poll()
		if effect == nil {
			break
		}
		if effect.Effect == nil {
			continue
		}
		body := scripted[effect.Kind]
		if body == nil {
			body = map[string]any{"result": "done"}
		}
		is(f.t, f.reply(*effect, body), "ok", "")
	}
	return result(f.t, pending)
}

const (
	buildA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func packageA() map[string]any {
	return map[string]any{"handle": "stage-a", "version": "2.0.0", "buildId": buildA, "archiveSha256": digest, "artifactSha256": digest}
}

var (
	doneBody = map[string]any{"result": "done"}
	lostBody = map[string]any{"result": "lost"}
	nothing  = map[string]any{"result": "restored", "restored": map[string]any{}}
	offering = map[string]any{"result": "found", "found": map[string]any{"available": true, "version": "2.0.0", "buildId": buildA, "choices": map[string]any{"read": true}}}
	staged   = map[string]any{"result": "staged", "package": packageA()}
)

// opened is a lifetime that initialized and found nothing retained.
func (f *fixture) opened(ports map[string]any) {
	f.t.Helper()
	open := f.start("release.update.open", deadlined(map[string]any{"ports": ports}))
	if ports["readOnQuit"] == true {
		f.answer(rules.ReadQuitPreference, map[string]any{"result": "confirmed", "enabled": false, "scope": "install-on-normal-quit"})
	}
	if ports["readAutomatic"] == true {
		f.answer(rules.ReadAutomatic, map[string]any{"result": "confirmed", "enabled": false})
	}
	f.answer(rules.RecoverRetained, nothing)
	if ports["readAutomatic"] == true || ports["readOnQuit"] == true {
		f.take(rules.Publish)
	}
	decode[wire.ReleaseUpdateState](f.t, result(f.t, open))
}

// command starts a command that takes only a deadline.
func (f *fixture) command(name string) <-chan envelope.Outcome {
	f.t.Helper()
	body := deadlined(nil)
	if name == "download" || name == "skip" || name == "later" {
		body["offer"] = f.offer
	}
	if name == "check" {
		body["manual"] = true
	}
	return f.start("release.update."+name, body)
}

// offered has one build on offer.
func (f *fixture) offered() {
	f.t.Helper()
	check := f.command("check")
	f.answer(rules.Publish, doneBody)
	f.answer(rules.Discover, offering)
	f.answer(rules.Publish, doneBody)
	is(f.t, result(f.t, check), "ok", "")
}

// downloading has an offered build whose transfer the desktop holds.
func (f *fixture) downloading() (wire.ReleaseUpdateEffect, <-chan envelope.Outcome) {
	f.t.Helper()
	f.offered()
	download := f.command("download")
	f.answer(rules.Publish, doneBody)
	return f.take(rules.Transfer), download
}

// retained has a package that is ready to apply.
func (f *fixture) retained() {
	f.t.Helper()
	transfer, download := f.downloading()
	is(f.t, f.reply(transfer, staged), "ok", "")
	f.answer(rules.Retain, doneBody)
	f.answer(rules.Publish, doneBody)
	is(f.t, result(f.t, download), "ok", "")
}

// names are the methods, one for each method of the service: open is
// initialize.
var names = []string{
	"acknowledge", "answer", "automatic", "check", "close", "confirm", "download", "later", "manual", "next", "onquit",
	"open", "prepare", "progress", "quit", "restart", "scheduled", "skip", "status",
}

// bodies is one well-formed request body of every method.
func bodies() map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, name := range names {
		out[name] = deadlined(nil)
	}
	out["open"]["ports"] = every()
	out["status"] = map[string]any{}
	out["check"]["manual"] = true
	for _, choice := range []string{"download", "skip", "later"} {
		out[choice]["offer"] = "shown.1"
	}
	out["confirm"]["version"] = "2.0.0"
	out["acknowledge"]["key"] = "noticed"
	out["automatic"]["enabled"] = true
	out["onquit"]["enabled"] = true
	out["quit"]["kind"], out["quit"]["deadlineAt"], out["quit"]["eligibility"] = "ordinary-quit", "9000", "eligible"
	out["next"] = map[string]any{"deadlineMillis": within(time.Second)}
	out["answer"] = map[string]any{"effect": "1", "kind": "publish", "body": doneBody}
	out["progress"] = map[string]any{"effect": "1", "stage": "verifying"}
	return out
}

func TestOneMethodForEachOfTheService(t *testing.T) {
	methods := New(nil).Methods()
	declared := []string{}
	for _, name := range wire.MethodNames() {
		if short, ok := strings.CutPrefix(name, "release.update."); ok {
			declared = append(declared, short)
		}
	}
	slices.Sort(declared)
	if !slices.Equal(declared, names) || len(methods) != len(names) {
		t.Fatal(declared, len(methods))
	}
	// Only these leave the pipe reader free: they wait.
	concurrent := []string{
		"acknowledge", "automatic", "check", "close", "confirm", "download", "later", "manual", "next", "onquit", "open",
		"prepare", "quit", "restart", "scheduled", "skip",
	}
	for _, name := range names {
		method := methods["release.update."+name]
		if method.Handle == nil || method.Concurrent != slices.Contains(concurrent, name) || (method.AfterReply != nil) != (name == "next") {
			t.Error(name, method.Concurrent, method.AfterReply != nil)
		}
	}
}

func TestEveryMethodBeforeOpenIsRefusedAndRunsNothing(t *testing.T) {
	bubble(t, func(f *fixture) {
		for _, name := range names {
			if name != "open" {
				is(t, f.call("release.update."+name, bodies()[name]), "refused", "update_not_open")
			}
		}
		if f.built() || len(f.timers.all()) != 0 {
			t.Fatal("something was built")
		}
	})
}

func TestARequestOfAnotherShapeIsRefused(t *testing.T) {
	bubble(t, func(f *fixture) {
		refused := func(name string, r envelope.Request) {
			t.Helper()
			is(t, f.serve("release.update."+name, r), "refused", "invalid_ingress_request")
		}
		for _, name := range names {
			method := "release.update." + name
			unknown := bodies()[name]
			unknown["extra"] = true
			refused(name, f.request(method, unknown))
			identity := f.request(method, bodies()[name])
			if identity.OperationID == "" {
				identity.OperationID = "operation"
			} else {
				identity.OperationID = ""
			}
			refused(name, identity)
			for _, deadline := range []string{within(-time.Second), within(16 * time.Second), "0"} {
				if body := bodies()[name]; body["deadlineMillis"] != nil {
					body["deadlineMillis"] = deadline
					refused(name, f.request(method, body))
				}
			}
		}
		if f.built() {
			t.Fatal("a refused open built the service")
		}
	})
}

func TestAWholeUpdateRoundTripsThroughTheWire(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(every())
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Discover, offering)
		f.answer(rules.ResolveFailure, doneBody)
		if effect := f.answer(rules.DescribeNotice, map[string]any{
			"result": "notice", "notice": map[string]any{"key": "offer", "seen": false},
		}); effect.View == nil || value(effect.Version) != "2.0.0" || effect.Reuse == nil {
			t.Fatalf("notice %+v", effect)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")

		seen := f.start("release.update.acknowledge", deadlined(map[string]any{"key": "offer"}))
		if effect := f.answer(rules.MarkSeen, doneBody); value(effect.Key) != "offer" {
			t.Fatalf("seen %+v", effect)
		}
		f.take(rules.Publish)
		is(t, result(t, seen), "ok", "")

		later := f.command("later")
		if effect := f.answer(rules.DeferBuild, doneBody); value(effect.BuildId) != buildA {
			t.Fatalf("defer %+v", effect)
		}
		f.answer(rules.ResolveFailure, doneBody)
		f.answer(rules.DescribeNotice, lostBody)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, later), "ok", "")
		if view := f.state().View; view.Phase != "available" || view.Deferred == nil || !*view.Deferred || view.Notice == nil {
			t.Fatalf("view %+v", view)
		}
	})
}

func TestAReadyPackageAndItsHandOffsRoundTrip(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("prepareLocal", "applyOnQuit", "writeOnQuit"))
		f.retained()
		restart := f.command("restart")
		f.answer(rules.Publish, doneBody)
		apply := f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_BROWSER_STATE_UNKNOWN"})
		if apply.Package == nil || apply.Package.Handle != "stage-a" || apply.Package.BuildId != buildA || apply.ConfirmedVersion != nil {
			t.Fatalf("apply %+v", apply)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, restart), "ok", "")
		confirm := f.start("release.update.confirm", deadlined(map[string]any{"version": "2.0.0"}))
		f.answer(rules.Publish, doneBody)
		if again := f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_WORK_PENDING"}); value(again.ConfirmedVersion) != "2.0.0" {
			t.Fatalf("confirmed %+v", again)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, confirm), "ok", "")

		replace := f.start("release.update.prepare", deadlined(map[string]any{"expectedBuildId": buildA}))
		is(t, result(t, replace), "ok", "")
		if f.poll() != nil {
			t.Fatal("a blocked package was replaced")
		}
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
		prepare := f.start("release.update.prepare", deadlined(map[string]any{"expectedBuildId": buildA}))
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Import, map[string]any{"result": "refused", "code": "UPDATE_LOCAL_MANIFEST_INVALID", "recovery": "not-required"})
		f.answer(rules.Publish, doneBody)
		is(t, result(t, prepare), "ok", "")
		if view := f.state().View; view.Phase != "ready" || value(view.BlockedBy) != "UPDATE_LOCAL_MANIFEST_INVALID" {
			t.Fatalf("view %+v", view)
		}
	})
}

func TestASkipRoundTrips(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		skip := f.command("skip")
		if effect := f.answer(rules.SkipBuild, doneBody); value(effect.BuildId) != buildA {
			t.Fatalf("skip %+v", effect)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, skip), "ok", "")
		for _, name := range []string{"manual", "scheduled"} {
			is(t, f.perform(f.command(name), map[string]map[string]any{"discover": offering}), "ok", "")
		}
	})
}

// A button keeps the identity displayed with its offer, even after a new build appears.
func TestStaleOfferChoicesHaveNoEffect(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		old := f.offer
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		next := map[string]any{"result": "found", "found": map[string]any{"available": true, "version": "2.0.0", "buildId": digest, "choices": map[string]any{"read": true}}}
		f.answer(rules.Discover, next)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
		current := f.offer
		if old == "" || current == "" || old == current {
			t.Fatal("offers did not change")
		}
		before, _ := json.Marshal(f.state())
		for _, name := range []string{"download", "skip", "later"} {
			choice := f.start("release.update."+name, deadlined(map[string]any{"offer": old}))
			is(t, result(t, choice), "ok", "")
			if f.poll() != nil {
				t.Fatalf("%s produced an effect", name)
			}
			after, _ := json.Marshal(f.state())
			if string(before) != string(after) {
				t.Fatalf("%s changed state", name)
			}
		}
	})
}
