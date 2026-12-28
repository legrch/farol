package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/release/v1/releasev1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/netgex/rpc"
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
	methods := methodsOf(t, New(lifetime), func() { _, _ = lifetime.Lose(context.Background(), owner.LoseCommand{}) })
	f := &fixture{t: t, lifetime: lifetime, methods: methods, clock: clock, timers: timers}
	pipe, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	f.pipe, f.hangUp = pipe, func() {
		// The server tells the methods and then ends what still runs. What a test
		// asks afterwards it asks beside that pipe.
		for _, method := range methods {
			if method.PeerGone != nil {
				method.PeerGone()
			}
		}
		end()
		f.pipe = context.Background()
	}
	return f
}

// methodsOf are the desktop methods over service, opened as boot does.
func methodsOf(t *testing.T, service releasev1connect.UpdateServiceHandler, lose func()) map[string]envelope.Method {
	t.Helper()
	server, procedures := connect.NewServer(), []string{}
	releasev1connect.RegisterUpdateServiceHandler(server, service)
	for spec := range server.Specs() {
		procedures = append(procedures, spec.Procedure)
	}
	opened, err := rpc.Bind(server, invocation.Name, procedures...)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, lose)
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
	methods := methodsOf(t, New(nil), func() {})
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
		if method.Handle == nil || method.Concurrent != slices.Contains(concurrent, name) || (method.AfterReply != nil) != (name == "next") ||
			(method.PeerGone != nil) != (name == "open") {
			t.Error(name, method.Concurrent, method.AfterReply != nil, method.PeerGone != nil)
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

// A caller that left before its method began is told nothing certain, and no owner
// hears of it.
func TestACallerThatLeftFirstReachesNoOwner(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(every())
		here, leave := context.WithCancel(f.pipe)
		leave()
		before, _ := json.Marshal(f.state())
		for _, name := range names {
			method := "release.update." + name
			out, err := f.methods[method].Handle(here, f.request(method, bodies()[name]))
			if err != nil {
				t.Fatal(name, err)
			}
			is(t, *out, "unknown", "update_command_pending")
		}
		after, _ := json.Marshal(f.state())
		if string(before) != string(after) || f.poll() != nil {
			t.Fatalf("the updater moved from %s to %s", before, after)
		}
	})
}

// gone is a command whose connection ended: it stops waiting at once, with what
// the service then said or with nothing, and never with a refusal. Nothing reads
// either answer.
func gone(t *testing.T, pending <-chan envelope.Outcome) {
	t.Helper()
	if outcome := result(t, pending); outcome.Status != "ok" && outcome.Code != "update_command_pending" {
		t.Fatalf("%+v", outcome)
	}
}

// lostChannel is what every way of losing the desktop leaves behind: nothing
// outstanding, no answer admitted and no other service.
func (f *fixture) lostChannel() wire.ReleaseUpdateState {
	t := f.t
	t.Helper()
	synctest.Wait()
	state := f.state()
	if !state.Lost || state.Pending != 0 {
		t.Fatalf("%+v", state)
	}
	is(t, f.call("release.update.open", deadlined(map[string]any{"ports": ported()})), "unavailable", "update_unavailable")
	if f.poll() != nil {
		t.Fatal("an effect left a lost channel")
	}
	return state
}

func TestALostPipeWithADownloadOut(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		transfer, download := f.downloading()
		f.hangUp()
		gone(t, download)
		state := f.lostChannel()
		// The transfer may have happened: unknown, never refused.
		if state.View.Phase != "failed" || state.View.RecoveryRequired == nil || !*state.View.RecoveryRequired {
			t.Fatalf("%+v", state.View)
		}
		is(t, f.reply(transfer, staged), "refused", "update_effect_not_outstanding")
		is(t, f.call("release.update.progress", map[string]any{"effect": value(transfer.Effect), "stage": "verifying"}), "refused", "update_effect_not_outstanding")
		if err := f.shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}

// A taken write may still land, so the close that follows is never clean.
func TestALostPipeWithAWriteOut(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.take(rules.WriteQuitPreference)
		f.hangUp()
		gone(t, written)
		f.lostChannel()
		is(t, f.call("release.update.close", deadlined(nil)), "unknown", "update_close_unconfirmed")
		if err := f.shutdown(); !errors.Is(err, errUnconfirmed) {
			t.Fatal("reported clean", err)
		}
	})
}

// A write still queued certainly never left, so it is refused and the close is
// confirmed.
func TestALostPipeWithSomethingQueued(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.hangUp()
		gone(t, written)
		f.lostChannel()
		is(t, f.call("release.update.close", deadlined(nil)), "ok", "")
		if err := f.shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}

// The server is real here: open waits for effects the same connection performs,
// and every request behind it is still read. The pipe ending ends the channel.
func TestAWaitingCommandLeavesThePipeReaderFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		server, err := desktopserver.New(desktopserver.Config{BuildID: "build", ProfileID: "test", Generation: "generation", Methods: f.methods})
		if err != nil {
			t.Fatal(err)
		}
		in, requests := io.Pipe()
		responses, out := io.Pipe()
		served := make(chan error, 1)
		go func() { served <- server.Serve(context.Background(), in, out) }()
		received := make(chan wire.Response, 16)
		go func() {
			for {
				data, err := ipc.ReadFrame(responses)
				if err != nil {
					return
				}
				var response wire.Response
				if json.Unmarshal(data, &response) != nil {
					return
				}
				received <- response
			}
		}()
		// A failed assertion still ends the server.
		defer func() {
			_ = requests.Close()
			_ = responses.Close()
		}()
		sequence := 0
		send := func(method string, body any) string {
			t.Helper()
			sequence++
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			call := wire.Call{Body: raw}
			if method != "core.handshake" {
				call.Context = &wire.Context{ProfileId: "test", BackendGeneration: "generation"}
			}
			if wire.RequiresOperationID(method) {
				operation := "operation-" + strconv.Itoa(sequence)
				call.OperationId = &operation
			}
			id := "desktop-call:a0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence)
			data, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: call})
			if err != nil || ipc.WriteFrame(requests, data) != nil {
				t.Fatal(method, err)
			}
			return id
		}
		// Replies of handlers beside the reader come in no promised order, so
		// each is kept under its request until asked for.
		arrived := map[string]wire.Response{}
		reply := func(id string) string {
			t.Helper()
			synctest.Wait()
			for len(received) != 0 {
				response := <-received
				if response.Id == nil {
					t.Fatalf("%+v", response.Error)
				}
				arrived[*response.Id] = response
				synctest.Wait()
			}
			response, ok := arrived[id]
			if !ok {
				t.Fatal("no reply: the reader is held")
			}
			if response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("%+v %+v", response.Result, response.Error)
			}
			return string(response.Result.Data)
		}
		reply(send("core.handshake", map[string]any{"protocolMajor": wire.ProtocolMajor, "protocolMinor": wire.ProtocolMinor, "buildId": "build", "profileId": "test"}))
		opening := send("release.update.open", deadlined(map[string]any{"ports": ported()}))
		var next wire.ReleaseUpdateNextResult
		taken := reply(send("release.update.next", map[string]any{"deadlineMillis": within(time.Second)}))
		if json.Unmarshal([]byte(taken), &next) != nil || next.Effect == nil || next.Effect.Kind != string(rules.RecoverRetained) {
			t.Fatal(taken)
		}
		status := reply(send("release.update.status", map[string]any{}))
		var state wire.ReleaseUpdateState
		if json.Unmarshal([]byte(status), &state) != nil || !state.Initializing || state.Pending != 1 {
			t.Fatal(status)
		}
		// The desktop answers on the same pipe, and a command that then waits for
		// an effect holds it no more than open did.
		answered := func(effect wire.ReleaseUpdateEffect, body map[string]any) {
			t.Helper()
			reply(send("release.update.answer", map[string]any{"effect": value(effect.Effect), "kind": effect.Kind, "body": body}))
		}
		answered(*next.Effect, nothing)
		reply(opening)
		send("release.update.check", deadlined(map[string]any{"manual": true}))
		// The check runs beside the reader: its first publication says it began.
		taken = reply(send("release.update.next", map[string]any{"deadlineMillis": within(time.Second)}))
		var published wire.ReleaseUpdateNextResult
		if json.Unmarshal([]byte(taken), &published) != nil || published.Effect == nil || published.Effect.Kind != string(rules.Publish) {
			t.Fatal(taken)
		}
		status = reply(send("release.update.status", map[string]any{}))
		if json.Unmarshal([]byte(status), &state) != nil || state.View.Phase != "checking" {
			t.Fatal(status)
		}
		// The desktop goes while a command waits for it.
		if err := requests.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		<-served
		is(t, f.call("release.update.status", map[string]any{}), "ok", "")
		if state := f.state(); !state.Lost {
			t.Fatalf("Lose was not called: %+v", state)
		}
		if err := f.shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}
