package route

import (
	"context"
	hashes "crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The scripted ports of the tests. Every port call passes probe: it checks that
// its caller does not hold the gate, and runs the event a test put at that call.

func sum(value string) string {
	digest := hashes.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// gate is the Service's gate and knows which goroutine holds it: that another
// one does says nothing of a caller.
type gate struct {
	mu     sync.Mutex
	holder atomic.Uint64
	// around runs a goroutine's take of the gate, where a test put it.
	around func(goroutine uint64, take func())
}

func (g *gate) Lock() {
	id := goroutine()
	take := func() {
		g.mu.Lock()
		g.holder.Store(id)
	}
	if g.around != nil {
		g.around(id, take)
		return
	}
	take()
}

func (g *gate) Unlock() {
	g.holder.Store(0)
	g.mu.Unlock()
}

// goroutine is the number the runtime prints for the caller's.
func goroutine() uint64 {
	var trace [32]byte
	header := strings.Fields(string(trace[:runtime.Stack(trace[:], false)]))
	id, err := strconv.ParseUint(header[1], 10, 64)
	if err != nil {
		panic(err)
	}
	return id
}

type world struct {
	t       testing.TB
	gate    *gate
	service *Service

	mu sync.Mutex
	// at runs inside the next call of the named port, once.
	at map[string]func()

	records *memory
	tasks   *registry
	page    *page
	host    *host
	clock   *clock
	entropy *entropy
	log     *words
}

func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{t: t, gate: &gate{}, at: map[string]func(){}}
	w.records = &memory{w: w, kept: map[string]string{}}
	w.tasks = &registry{w: w, tasks: map[string]*task{}, writes: map[string][]string{}, answers: map[string]peer.TaskAnswer{},
		busy: map[string]bool{}}
	w.page = &page{w: w}
	w.host = &host{w: w}
	w.clock = &clock{w: w, now: time.Unix(1_700_000_000, 0), alarms: map[*alarm]struct{}{}}
	w.entropy = &entropy{w: w}
	w.log = &words{w: w}
	w.service = w.open(w.records)
	return w
}

func (w *world) open(records repo.TurnAdmissionStore) *Service {
	w.t.Helper()
	service, err := New(Dependencies{Gate: w.gate, Records: records, Tasks: w.tasks, Page: w.page, Host: w.host,
		Clock: w.clock, Entropy: w.entropy, Log: w.log})
	if err != nil {
		w.t.Fatal(err)
	}
	return service
}

func (w *world) probe(name string) {
	w.mu.Lock()
	hook := w.at[name]
	delete(w.at, name)
	w.mu.Unlock()
	if w.gate.holder.Load() == goroutine() {
		w.t.Error("a port was called under the gate:", name)
		return
	}
	if hook != nil {
		hook()
	}
}

type memory struct {
	w       *world
	mu      sync.Mutex
	kept    map[string]string
	admit   repo.TurnAdmission
	forced  bool
	release repo.TurnRelease
	// released counts the Release calls per key.
	released []string
}

func (m *memory) Admit(_ context.Context, key, intent string) repo.TurnAdmission {
	m.w.probe("records.admit")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forced {
		return m.admit
	}
	if stored, found := m.kept[key]; found {
		if stored == intent {
			return repo.TurnReplayed
		}
		return repo.TurnConflict
	}
	m.kept[key] = intent
	return repo.TurnAdmitted
}

func (m *memory) Release(_ context.Context, key string) repo.TurnRelease {
	m.w.probe("records.release")
	m.mu.Lock()
	defer m.mu.Unlock()
	m.released = append(m.released, key)
	if m.release != "" {
		return m.release
	}
	delete(m.kept, key)
	return repo.TurnReleased
}

func (m *memory) has(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, found := m.kept[key]
	return found
}

// task mimics what the live task registry keeps of one thread's latest turn.
type task struct {
	admission                         string
	epoch                             uint64
	settled, cancelled, cancelUnknown bool
}

type ticket struct {
	thread, admission string
	epoch             uint64
	settled           bool
}

type registry struct {
	w       *world
	mu      sync.Mutex
	tasks   map[string]*task
	writes  map[string][]string
	calls   []string
	tickets []ticket
	// answers forces the answer of a method; TaskUnreadable still writes.
	answers map[string]peer.TaskAnswer
	// nameless: Begin answers without an admission.
	nameless bool
	// late is what a nameless Begin yields later.
	late chan string
	// busy and faults check that the calls of a thread come one at a time and
	// in the order of their turns.
	busy   map[string]bool
	faults []string
}

// enter records one call and answers what was forced for it.
func (r *registry) enter(method, thread string, epoch uint64, detail string) (peer.TaskAnswer, func()) {
	r.mu.Lock()
	if r.busy[thread] {
		r.faults = append(r.faults, "two calls of "+thread+" at once: "+method)
	}
	r.busy[thread] = true
	r.mu.Unlock()
	r.w.probe("tasks." + method)
	r.mu.Lock()
	entry := strings.TrimSpace(fmt.Sprintf("%s %s %d %s", method, thread, epoch, detail))
	if last := r.tasks[thread]; last != nil && epoch < last.epoch {
		r.faults = append(r.faults, "a call of an older turn: "+entry)
	}
	r.calls = append(r.calls, entry)
	answer, forced := r.answers[method]
	if !forced {
		answer = peer.TaskAnswer{Outcome: peer.TaskDone}
	}
	return answer, func() {
		r.busy[thread] = false
		r.mu.Unlock()
	}
}

func (r *registry) move(thread, to string) { r.writes[thread] = append(r.writes[thread], to) }

func (r *registry) Begin(_ context.Context, thread string, epoch uint64) peer.TaskBegun {
	answer, leave := r.enter("begin", thread, epoch, "")
	defer leave()
	admission := "task-" + thread
	if answer.Outcome != peer.TaskRefused {
		r.tasks[thread] = &task{admission: admission, epoch: epoch}
	}
	if r.nameless {
		admission = ""
	}
	var late <-chan string
	if r.late != nil {
		late = r.late
	}
	return peer.TaskBegun{Answer: answer, Admission: admission, Late: late}
}

func (r *registry) named(t peer.TaskTurn) *task {
	held := r.tasks[t.Thread]
	if held == nil || held.admission != t.Admission || held.epoch != t.Epoch {
		return nil
	}
	return held
}

func (r *registry) Launch(_ context.Context, t peer.TaskTurn) peer.TaskAnswer {
	answer, leave := r.enter("launch", t.Thread, t.Epoch, "")
	defer leave()
	if r.named(t) == nil {
		return peer.TaskAnswer{Outcome: peer.TaskRefused}
	}
	return answer
}

func (r *registry) Settle(_ context.Context, t peer.TaskTurn, result turn.Write) peer.TaskAnswer {
	word := map[turn.Write]string{turn.TaskIdle: "idle", turn.TaskUnknown: "outcome_unknown"}[result]
	answer, leave := r.enter("settle", t.Thread, t.Epoch, word)
	defer leave()
	held := r.named(t)
	if held == nil || word == "" {
		r.faults = append(r.faults, "a settlement of no begun turn: "+t.Thread+" "+word)
		return peer.TaskAnswer{Outcome: peer.TaskRefused}
	}
	if answer.Outcome == peer.TaskRefused {
		return answer
	}
	held.settled = true
	switch {
	case held.cancelled:
	case result == turn.TaskUnknown || held.cancelUnknown:
		r.move(t.Thread, "outcome_unknown")
	default:
		r.move(t.Thread, "idle")
	}
	return answer
}

func (r *registry) StartCancel(_ context.Context, t peer.TaskTurn) peer.TaskTicket {
	answer, leave := r.enter("start", t.Thread, t.Epoch, "")
	defer leave()
	held := r.named(t)
	if held == nil {
		return peer.TaskTicket{Answer: peer.TaskAnswer{Outcome: peer.TaskRefused}}
	}
	if answer.Outcome != peer.TaskDone {
		return peer.TaskTicket{Answer: answer}
	}
	r.tickets = append(r.tickets, ticket{t.Thread, t.Admission, t.Epoch, held.settled})
	return peer.TaskTicket{Answer: answer, Ticket: fmt.Sprint(len(r.tickets) - 1)}
}

func (r *registry) FinishCancel(_ context.Context, c peer.TaskCancel) peer.TaskAnswer {
	word := map[turn.Write]string{turn.TaskCancelled: "cancelled", turn.TaskUnknown: "outcome_unknown"}[c.Result]
	answer, leave := r.enter("finish", c.Turn.Thread, c.Turn.Epoch, word)
	defer leave()
	var n int
	if _, err := fmt.Sscan(c.Ticket, &n); err != nil || word == "" || n >= len(r.tickets) {
		r.faults = append(r.faults, "a Cancel without its ticket: "+c.Turn.Thread)
		return peer.TaskAnswer{Outcome: peer.TaskRefused}
	}
	held, taken := r.tasks[c.Turn.Thread], r.tickets[n]
	if answer.Outcome == peer.TaskRefused {
		return answer
	}
	if held.admission != taken.admission || c.Now != taken.epoch ||
		taken.epoch < held.epoch || taken.settled || (c.Result == turn.TaskUnknown && held.settled) {
		return peer.TaskAnswer{Outcome: peer.TaskRefused}
	}
	held.cancelled = held.cancelled || c.Result == turn.TaskCancelled
	held.cancelUnknown = held.cancelUnknown || c.Result == turn.TaskUnknown
	r.move(c.Turn.Thread, word)
	return answer
}

func (r *registry) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *registry) wrote(thread string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.writes[thread], ",")
}

type page struct {
	w     *world
	mu    sync.Mutex
	stops int
	// stop answers a Stop; without it the page proves it.
	stop func(ctx context.Context, thread string, epoch uint64) turn.Stop
}

func (p *page) Stop(ctx context.Context, thread string, epoch uint64) turn.Stop {
	p.w.probe("page.stop")
	p.mu.Lock()
	p.stops++
	stop := p.stop
	p.mu.Unlock()
	if stop == nil {
		return turn.StopCancelled
	}
	return stop(ctx, thread, epoch)
}

func (p *page) asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stops
}

// held makes every Stop wait for an answer sent on the channel returned, or for
// its context, and says on arrived that one is out.
func (p *page) held() (arrived chan uint64, answer chan turn.Stop) {
	arrived, answer = make(chan uint64, 16), make(chan turn.Stop)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop = func(ctx context.Context, _ string, epoch uint64) turn.Stop {
		arrived <- epoch
		select {
		case value := <-answer:
			return value
		case <-ctx.Done():
			return turn.StopUnknown
		}
	}
	return arrived, answer
}

type host struct {
	w    *world
	mu   sync.Mutex
	ends []turn.Ending
	// changes counts the Changed calls.
	changes int
	// told runs for each ending.
	told func(turn.Ending)
}

func (h *host) Ended(ending turn.Ending) {
	h.w.probe("host.ended")
	h.mu.Lock()
	h.ends = append(h.ends, ending)
	told := h.told
	h.mu.Unlock()
	if told != nil {
		told(ending)
	}
}

func (h *host) Changed() {
	h.w.probe("host.changed")
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changes++
}

func (h *host) changed() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changes
}

func (h *host) endings() []turn.Ending {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.ends)
}

type alarm struct {
	c   *clock
	due time.Time
	run func()
}

func (a *alarm) Stop() bool {
	a.c.w.probe("alarm.stop")
	a.c.mu.Lock()
	defer a.c.mu.Unlock()
	_, live := a.c.alarms[a]
	delete(a.c.alarms, a)
	return live
}

type clock struct {
	w      *world
	mu     sync.Mutex
	now    time.Time
	alarms map[*alarm]struct{}
	// rings makes the next alarms run before After returns.
	rings bool
}

func (c *clock) Now() time.Time {
	c.w.probe("clock.now")
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) After(d time.Duration, run func()) client.Alarm {
	c.w.probe("clock.after")
	c.mu.Lock()
	defer c.mu.Unlock()
	a := &alarm{c, c.now.Add(d), run}
	// One that is due at once, or made to ring, has run before it is returned.
	if d <= 0 || c.rings {
		c.now = c.now.Add(max(d, 0))
		c.mu.Unlock()
		defer c.mu.Lock()
		run()
		return a
	}
	c.alarms[a] = struct{}{}
	return a
}

// advance moves time and runs, on this goroutine, the alarms that are due.
func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		var next *alarm
		c.mu.Lock()
		for a := range c.alarms {
			if !a.due.After(c.now) && (next == nil || a.due.Before(next.due)) {
				next = a
			}
		}
		delete(c.alarms, next)
		c.mu.Unlock()
		if next == nil {
			return
		}
		next.run()
	}
}

func (c *clock) armed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.alarms)
}

type entropy struct {
	w     *world
	mu    sync.Mutex
	drawn int
	fail  bool
}

func (e *entropy) Draw() (string, error) {
	e.w.probe("entropy.draw")
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fail {
		return "", errors.New("no entropy")
	}
	e.drawn++
	return fmt.Sprintf("%016x", e.drawn), nil
}

type words struct {
	w     *world
	mu    sync.Mutex
	lines []string
}

func (l *words) Println(values ...any) {
	l.w.probe("log")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.TrimSpace(fmt.Sprintln(values...)))
}

func (l *words) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, ";")
}

// What names a request of the tests.

func keyOf(thread, name string) string { return sum("identity|" + thread + "|" + name) }

func requestOf(thread, name string, mentions ...turn.Mention) turn.Request {
	key := keyOf(thread, name)
	return turn.Request{Thread: thread, Key: key, Binding: sum("binding|" + key), Mentions: mentions}
}

var intent = sum("intent")

var ctx = context.Background()

// The steps of one admission, each of which must succeed.

func (w *world) receive(thread, name string) *ReceiveResult {
	w.t.Helper()
	got, err := w.service.Receive(ctx, ReceiveCommand{requestOf(thread, name)})
	if err != nil {
		w.t.Fatal("receive", name, err)
	}
	return got
}

func (w *world) admitted(thread, name string) *ReceiveResult {
	w.t.Helper()
	got := w.receive(thread, name)
	if _, err := w.service.Admit(ctx, AdmitCommand{got.Turn, intent}); err != nil {
		w.t.Fatal("admit", name, err)
	}
	return got
}

func (w *world) begun(thread, name string) *ReceiveResult {
	w.t.Helper()
	got := w.admitted(thread, name)
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); err != nil {
		w.t.Fatal("begin", name, err)
	}
	return got
}

type running struct {
	id    turn.ID
	round turn.RoundID
	epoch uint64
}

func (w *world) started(thread, name string) running {
	w.t.Helper()
	got := w.begun(thread, name)
	launched, err := w.service.Start(ctx, StartCommand{got.Turn})
	if err != nil {
		w.t.Fatal("start", name, err)
	}
	return running{got.Turn, got.Round, launched.Epoch}
}

// sent is a running turn whose Send was pressed.
func (w *world) sent(thread, name string) running {
	w.t.Helper()
	r := w.started(thread, name)
	granted := w.grant(r)
	if granted.Permit != turn.Granted {
		w.t.Fatal("grant", granted.Permit)
	}
	w.report(r, granted.Grant, turn.SendPressed)
	return r
}

func (w *world) grant(r running) *GrantResult {
	w.t.Helper()
	got, err := w.service.Grant(ctx, GrantCommand{r.id, r.epoch})
	if err != nil {
		w.t.Fatal(err)
	}
	return got
}

func (w *world) report(r running, grant turn.GrantID, outcome turn.Activation) bool {
	w.t.Helper()
	got, err := w.service.Report(ctx, ReportCommand{r.id, r.epoch, grant, outcome})
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Accepted
}

func (w *world) settle(r running, state turn.PageState) *SettleResult {
	w.t.Helper()
	got, err := w.service.Settle(ctx, SettleCommand{r.id, turn.Page{State: state, Matches: true}})
	if err != nil {
		w.t.Fatal(err)
	}
	return got
}

// answer delivers answer text and completes the turn.
func (w *world) answer(r running) *SettleResult {
	w.t.Helper()
	if _, err := w.service.Deliver(ctx, DeliverCommand{r.id, true}); err != nil {
		w.t.Fatal(err)
	}
	return w.settle(r, turn.PageCompleted)
}

func (w *world) cancel(thread string, epoch uint64) turn.Stop {
	w.t.Helper()
	got, err := w.service.Cancel(ctx, CancelCommand{thread, epoch})
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Stop
}

func (w *world) active() int {
	w.t.Helper()
	got, err := w.service.Inspect(ctx, InspectQuery{})
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Active
}

func (w *world) close() {
	w.t.Helper()
	result, err := w.service.Close(ctx, CloseCommand{})
	if err != nil || !result.Confirmed {
		w.t.Fatal(result, err)
	}
}

// eventually waits for what another goroutine does.
func (w *world) eventually(what string, done func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			w.t.Fatal("never:", what)
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// line is the end of a thread's line of registry calls: it changes when a
// transition takes a place in it.
func (w *world) line(thread string) chan struct{} {
	w.gate.Lock()
	defer w.gate.Unlock()
	return w.service.writes[thread]
}

func got[T any](t testing.TB, from <-chan T) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(20 * time.Second):
		t.Fatal("never answered")
		var none T
		return none
	}
}

func TestNewRequiresEveryPortAndTouchesNone(t *testing.T) {
	w := newWorld(t)
	full := Dependencies{Gate: w.gate, Records: w.records, Tasks: w.tasks, Page: w.page, Host: w.host,
		Clock: w.clock, Entropy: w.entropy, Log: w.log}
	for name, without := range map[string]func(*Dependencies){
		"gate": func(d *Dependencies) { d.Gate = nil }, "records": func(d *Dependencies) { d.Records = nil },
		"tasks": func(d *Dependencies) { d.Tasks = nil }, "page": func(d *Dependencies) { d.Page = nil },
		"host": func(d *Dependencies) { d.Host = nil }, "clock": func(d *Dependencies) { d.Clock = nil },
		"entropy": func(d *Dependencies) { d.Entropy = nil }, "log": func(d *Dependencies) { d.Log = nil },
	} {
		parts := full
		without(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, turn.Invalid) {
			t.Error(name, err)
		}
	}
	if len(w.tasks.seen()) != 0 || w.clock.armed() != 0 || w.service.running != 0 {
		t.Fatal("New did something")
	}
}
