package update

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// The desktop, the clock and the timers here are scripts. They prove the
// ownership of effects and commands, not any package, helper or renderer.

const patience = 5 * time.Second

// lock is a gate that can be asked whether anyone holds it, and that lets a test
// look at the service at the end of every critical section.
type lock struct {
	mu     sync.Mutex
	before func()
}

func (l *lock) Lock() { l.mu.Lock() }

func (l *lock) Unlock() {
	if l.before != nil {
		l.before()
	}
	l.mu.Unlock()
}

func (l *lock) free() bool {
	if !l.mu.TryLock() {
		return false
	}
	l.mu.Unlock()
	return true
}

type clock struct {
	mu     sync.Mutex
	now    int64
	broken bool
	reads  int
	called func()
}

func (c *clock) Milliseconds() (int64, bool) {
	if c.called != nil {
		c.called()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return c.now, !c.broken
}

func (c *clock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

type timer struct {
	after   time.Duration
	fired   chan time.Time
	stopped chan struct{}
}

type timers struct {
	mu   sync.Mutex
	made []*timer
	// created runs inside Timer.
	created func()
}

func (s *timers) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	if s.created != nil {
		s.created()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	made := &timer{after: after, fired: make(chan time.Time, 1), stopped: make(chan struct{})}
	s.made = append(s.made, made)
	return made.fired, func() bool {
		close(made.stopped)
		return true
	}
}

func (s *timers) all() []*timer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*timer(nil), s.made...)
}

// asked is a context that reports that somebody waits for it. With an error it
// ends right then, which makes a poll that takes only what is already there.
type asked struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
	err     error
}

func ask(err error) *asked {
	return &asked{Context: context.Background(), waiting: make(chan struct{}), err: err}
}

func (a *asked) Done() <-chan struct{} {
	a.once.Do(func() { close(a.waiting) })
	if a.err == nil {
		return nil
	}
	return a.waiting
}

func (a *asked) Err() error {
	select {
	case <-a.waiting:
		return a.err
	default:
		return nil
	}
}

type fixture struct {
	t       *testing.T
	service *Service
	gate    *lock
	clock   *clock
	timers  *timers
	keeper  *keeper
	// handed holds the kinds of the effects taken.
	handed map[uint64]rules.EffectKind
}

// keeper is the launcher: gone once it cannot keep a helper. asked runs inside
// Available.
type keeper struct {
	gone  bool
	asked func()
}

func (k *keeper) Available() bool {
	if k.asked != nil {
		k.asked()
	}
	return !k.gone
}

func setup(t *testing.T, ports rules.Ports) *fixture {
	f := &fixture{t: t, gate: &lock{}, clock: &clock{now: 1_000}, timers: &timers{}, keeper: &keeper{}, handed: map[uint64]rules.EffectKind{}}
	f.service = New(ports, f.clock, f.timers, f.gate, f.keeper)
	return f
}

func every() rules.Ports {
	return rules.Ports{
		ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true,
		Notice: true, NoticeSeen: true, FailureResolved: true, PrepareLocal: true, ApplyOnQuit: true,
	}
}

// pending is one command in flight.
type pending struct {
	t      *testing.T
	done   chan struct{}
	err    error
	cancel context.CancelFunc
}

type watched struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (w *watched) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

// call runs a command and returns once it is applied.
func (f *fixture) call(run func(context.Context) error) *pending {
	f.t.Helper()
	inner, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	ctx := &watched{Context: inner, waiting: make(chan struct{})}
	p := &pending{t: f.t, done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(p.done)
		p.err = run(ctx)
	}()
	select {
	case <-ctx.waiting:
	case <-p.done:
	case <-time.After(patience):
		f.t.Fatal("command not applied")
	}
	return p
}

func (p *pending) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *pending) result() error {
	p.t.Helper()
	select {
	case <-p.done:
		return p.err
	case <-time.After(patience):
		p.t.Fatal("command did not complete")
		return nil
	}
}

func (p *pending) succeeds() {
	p.t.Helper()
	if err := p.result(); err != nil {
		p.t.Fatal(err)
	}
}

// poll takes what is queued, or reports why nothing came.
func (f *fixture) poll() (rules.Effect, error) {
	next, err := f.service.Next(ask(context.Canceled), NextCommand{})
	if err != nil {
		return rules.Effect{}, err
	}
	if id := next.Effect.ID; id != 0 {
		if f.handed[id] != "" {
			f.t.Fatalf("effect %d handed out twice", id)
		}
		f.handed[id] = next.Effect.Kind
	}
	return next.Effect, nil
}

func (f *fixture) take(kind rules.EffectKind) rules.Effect {
	f.t.Helper()
	effect, err := f.poll()
	if err != nil || effect.Kind != kind {
		f.t.Fatalf("take %s: %s %v", kind, effect.Kind, err)
	}
	return effect
}

func (f *fixture) nothing() {
	f.t.Helper()
	if effect, err := f.poll(); !errors.Is(err, context.Canceled) {
		f.t.Fatalf("queued %s %v", effect.Kind, err)
	}
}

func (f *fixture) answer(effect uint64, answer rules.Answer) rules.Rejection {
	f.t.Helper()
	result, err := f.service.Answer(context.Background(), AnswerCommand{Effect: effect, Kind: f.handed[effect], Answer: answer})
	if err != nil {
		f.t.Fatal(err)
	}
	return result.Rejection
}

// reply takes the next effect and answers it.
func (f *fixture) reply(kind rules.EffectKind, answer rules.Answer) rules.Effect {
	f.t.Helper()
	effect := f.take(kind)
	if rejected := f.answer(effect.ID, answer); rejected != rules.Applied {
		f.t.Fatalf("answer %s rejected %d", kind, rejected)
	}
	return effect
}

func (f *fixture) status() StatusResult {
	f.t.Helper()
	status, err := f.service.Status(context.Background(), StatusQuery{})
	if err != nil {
		f.t.Fatal(err)
	}
	return *status
}

func (f *fixture) initialize(ctx context.Context) error {
	_, err := f.service.Initialize(ctx, InitializeCommand{})
	return err
}

func (f *fixture) check(ctx context.Context) error {
	_, err := f.service.Check(ctx, CheckCommand{Manual: true})
	return err
}

func (f *fixture) download(ctx context.Context) error {
	_, err := f.service.Download(ctx, DownloadCommand{})
	return err
}

func (f *fixture) restart(ctx context.Context) error {
	_, err := f.service.Restart(ctx, RestartCommand{})
	return err
}

func (f *fixture) close(ctx context.Context) error {
	_, err := f.service.Close(ctx, CloseCommand{})
	return err
}

var (
	build  = strings.Repeat("b", 64)
	staged = rules.Package{
		Handle: "retained", Version: "2.0.0", BuildID: build,
		ArchiveSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("c", 64),
	}
	none  = rules.Found{Choices: rules.Choices{Read: true}}
	found = rules.Found{Available: true, Version: "2.0.0", BuildID: build, Choices: rules.Choices{Read: true}}
)

func confirmed(enabled bool, scope rules.Scope) rules.Preference {
	return rules.Preference{Status: rules.Confirmed, Enabled: enabled, Scope: scope}
}

// started initializes a lifetime with what recovery found. The choices it reads
// are confirmed: installing on Quit, nothing automatic.
func (f *fixture) started(restored rules.Restored) {
	f.t.Helper()
	p := f.call(f.initialize)
	for p.running() {
		effect, err := f.poll()
		if errors.Is(err, context.Canceled) {
			break
		}
		if err != nil {
			f.t.Fatal(err)
		}
		var answer rules.Answer = rules.Done{}
		switch effect.Kind {
		case rules.ReadQuitPreference:
			answer = confirmed(true, rules.OnNormalQuit)
		case rules.ReadAutomatic:
			answer = confirmed(false, "")
		case rules.RecoverRetained:
			answer = restored
		case rules.DescribeNotice:
			answer = rules.Notice{Key: "noticed"}
		}
		f.answer(effect.ID, answer)
	}
	p.succeeds()
	f.drain()
}

// drain performs what is left without any waiting command: publications and
// notices.
func (f *fixture) drain() {
	f.t.Helper()
	for {
		effect, err := f.poll()
		if err != nil {
			return
		}
		switch {
		case effect.ID == 0:
		case effect.Kind == rules.Publish, effect.Kind == rules.ResolveFailure:
			f.answer(effect.ID, rules.Done{})
		case effect.Kind == rules.DescribeNotice:
			f.answer(effect.ID, rules.Notice{Key: "noticed"})
		default:
			f.t.Fatalf("left over %s", effect.Kind)
		}
	}
}

// offered is an initialized lifetime with a discovered build.
func (f *fixture) offered() {
	f.t.Helper()
	f.started(rules.Restored{})
	p := f.call(f.check)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, found)
	f.drain()
	p.succeeds()
}

// retained is an initialized lifetime that recovered a ready package.
func (f *fixture) retained() {
	f.t.Helper()
	f.started(rules.Restored{Retained: true, Package: staged})
}

func kinds(effects []rules.Effect) []rules.EffectKind {
	var out []rules.EffectKind
	for _, effect := range effects {
		out = append(out, effect.Kind)
	}
	return out
}

func TestEffectsLeaveInTheOrderOfTheReductions(t *testing.T) {
	f := setup(t, every())
	f.started(rules.Restored{})
	// Three inputs queue three effects before anybody takes one.
	f.call(f.check)
	f.call(func(ctx context.Context) error {
		_, err := f.service.SetAutomatic(ctx, SetAutomaticCommand{Enabled: true})
		return err
	})
	f.call(f.close)
	var taken []rules.Effect
	for range 3 {
		effect, err := f.poll()
		if err != nil {
			t.Fatal(err)
		}
		taken = append(taken, effect)
	}
	if want := []rules.EffectKind{rules.Publish, rules.WriteAutomatic, rules.CancelPending}; !reflect.DeepEqual(kinds(taken), want) {
		t.Fatalf("order %v", kinds(taken))
	}
	if taken[0].ID == 0 || taken[1].ID <= taken[0].ID || taken[2].ID != 0 {
		t.Fatalf("identities %d %d %d", taken[0].ID, taken[1].ID, taken[2].ID)
	}
}

func TestTheClockIsReadOncePerInput(t *testing.T) {
	f := setup(t, rules.Ports{})
	p := f.call(f.initialize)
	f.reply(rules.RecoverRetained, rules.Restored{})
	p.succeeds()
	if f.clock.count() != 3 {
		t.Fatalf("a command, a hand-out and an answer read %d times", f.clock.count())
	}
	f.status()
	if f.clock.count() != 3 {
		t.Fatal("an observation read the clock")
	}
}

func TestAnUnreadableClockIsNoTime(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.started(rules.Restored{})
	f.clock.broken = true
	if err := f.call(f.check).result(); !errors.Is(err, ErrFailed) {
		t.Fatalf("check %v", err)
	}
	f.nothing()
}

func TestNoPortIsCalledUnderTheGate(t *testing.T) {
	f := setup(t, every())
	held := func() {
		// Nothing else runs here, so a taken gate is this call's own caller.
		deadline := time.Now().Add(patience)
		for !f.gate.free() {
			if time.Now().After(deadline) {
				t.Error("a port was called under the gate")
				return
			}
		}
	}
	f.clock.called, f.timers.created = held, held
	f.offered()
	p := f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	f.take(rules.Transfer)
	f.service.Lose(context.Background(), LoseCommand{})
	p.result()
	if len(f.timers.all()) == 0 {
		t.Fatal("no timer was asked for")
	}
}
