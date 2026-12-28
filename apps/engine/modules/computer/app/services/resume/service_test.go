package resume

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const build = "this-build"

// The saved document of a connection that was ready over two checked folders.
func ready() *document.Object {
	folder := func(id string) string {
		return `{"workspaceId":"` + id + `","root":"/` + id + `","access":"write","rootIdentity":{"device":"5","inode":"98"},` +
			`"accessCheck":{"buildId":"this-build","computerGeneration":7,"rootIdentity":{"device":"5","inode":"98"}}}`
	}
	value, err := document.Decode([]byte(`{"revision":9,"nativeHosts":{"taskRoute":null},` +
		`"computer":{"generation":7,"workspaces":[` + folder("other") + `,` + folder("written") + `],"pendingEdit":null},` +
		`"setup":{"computer":{"reachable":"reachable","outcomeUnknown":false,` +
		`"verified":{"configRevision":7,"workspaceId":"written","buildId":"this-build"}},` +
		`"connect":{"configured":true,"unavailable":null,"outcomeUnknown":false}},` +
		`"connectors":{"secureMcp":{"generation":3,"profile":"farol","tunnelId":"tunnel","tunnelClient":{},"credential":"stored",` +
		`"runtime":{"state":"ready","connectorGeneration":3,"computerGeneration":7,"buildId":"this-build"}}}}`))
	if err != nil {
		panic(err)
	}
	return value.(*document.Object)
}

func revised(d *document.Object) *document.Object {
	return d.With("revision", float64(d.Count("revision")+1))
}

// marked is a document over which a file outcome is unknown.
func marked(d *document.Object) *document.Object {
	return revised(d).With("setup.computer.outcomeUnknown", true).With("setup.computer.reachable", "unknown").
		With("setup.computer.verified", nil)
}

// older is a document whose folders were checked by another build.
func older(d *document.Object) *document.Object {
	d = d.With("setup.computer.verified.buildId", "old-build")
	workspaces := []any{}
	for _, member := range d.List("computer.workspaces") {
		workspaces = append(workspaces, member.(*document.Object).With("accessCheck.buildId", "old-build"))
	}
	return d.With("computer.workspaces", workspaces)
}

// checked is the write of one folder's passed check.
func checked(d *document.Object, id string) *document.Object {
	workspaces := []any{}
	for _, member := range d.List("computer.workspaces") {
		folder := member.(*document.Object)
		if folder.Text("workspaceId") == id {
			folder = folder.With("accessCheck", document.New(
				document.Pair{Key: "buildId", Value: build},
				document.Pair{Key: "computerGeneration", Value: float64(7)},
				document.Pair{Key: "rootIdentity", Value: folder.Get("rootIdentity")}))
		}
		workspaces = append(workspaces, folder)
	}
	return revised(d).With("computer.workspaces", workspaces).With("setup.computer", document.New(
		document.Pair{Key: "reachable", Value: "reachable"},
		document.Pair{Key: "outcomeUnknown", Value: false},
		document.Pair{Key: "verified", Value: document.New(
			document.Pair{Key: "configRevision", Value: float64(7)},
			document.Pair{Key: "workspaceId", Value: id},
			document.Pair{Key: "buildId", Value: build})}))
}

// world is every owner around the service, scripted. Its fields are set before
// a run and read after one.
type world struct {
	t       *testing.T
	service *Service

	mu    sync.Mutex
	held  *document.Object
	log   []string
	facts capability.ResumeFacts
	state capability.ResumeState
	// configuring: a configuration request is being served.
	configuring bool
	// standing counts the quiets not yet released.
	standing int
	// taken are the holds somebody else has.
	taken   map[string]bool
	missing bool
	// unmeasured: the folder is not measured within the bound.
	unmeasured bool
	// unreadable: the file cannot be read anew.
	unreadable bool
	// unpublished: an approval that a write left is still owed.
	unpublished bool
	inode       string
	// The answers; nil succeeds and writes what the owner would write.
	verify   func(context.Context, capability.ResumeVerification) capability.ResumeAnswer
	start    func(context.Context) capability.ResumeAnswer
	stop     func() capability.ResumeAnswer
	recorded capability.RecordStatus
	withdraw capability.RecordStatus
	// reading runs before a document is answered.
	reading func()
	// measuring runs while the folder is measured, drained and withdrawing
	// behind the write of the drained record and of a withdrawal.
	measuring, drained, withdrawing func()
	// taking runs while a hold is being taken: after every look that came before
	// it, before every look under it.
	taking func(name string)

	waits []*waiting
}

type waiting struct {
	fire chan time.Time
	live bool
}

func compose(t *testing.T, held *document.Object) *world {
	w := &world{t: t, held: held, taken: map[string]bool{}, inode: "98",
		recorded: capability.RecordDone, withdraw: capability.RecordDone}
	w.service = New(Dependencies{Records: w, Checks: w, Connector: w, Folders: w, Desktop: w,
		Authority: &hold{w, "authority"}, Slot: &hold{w, "slot"}, Timers: w, BuildID: build})
	t.Cleanup(w.close)
	return w
}

func (w *world) note(event string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.log = append(w.log, event)
}

// events answers what was asked since the last call.
func (w *world) events() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := strings.Join(w.log, " ")
	w.log = nil
	return out
}

func (w *world) expect(events string) {
	w.t.Helper()
	if got := w.events(); got != events {
		w.t.Fatalf("asked\n got %s\nwant %s", got, events)
	}
}

func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func (w *world) write(change func(*document.Object) *document.Object) {
	w.set(func() { w.held = change(w.held) })
}

func (w *world) document() *document.Object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.held
}

func (w *world) Current(context.Context) *document.Object {
	w.mu.Lock()
	reading := w.reading
	w.mu.Unlock()
	if reading != nil {
		reading()
	}
	return w.document()
}

// Reread answers the file, which here is what is held.
func (w *world) Reread(context.Context) *document.Object {
	w.note("reread")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.unreadable {
		return nil
	}
	return w.held
}

// Owed notes only an approval that is owed: none is, by default.
func (w *world) Owed(context.Context) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.unpublished {
		w.log = append(w.log, "owed")
	}
	return w.unpublished
}

// RecordDrained writes what Go's stop rule publishes for a drain.
func (w *world) RecordDrained(context.Context) capability.Recorded {
	w.note("record")
	if w.drained != nil {
		defer w.drained()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.recorded != capability.RecordDone {
		return capability.Recorded{Status: w.recorded}
	}
	next, err := settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, connector.Stop{Purpose: connector.StopForUpdate}, "2026-10-01T01:00:00.000Z")
	})(w.held)
	if err != nil {
		return capability.Recorded{Status: capability.RecordRefused}
	}
	w.held = next
	return capability.Recorded{Status: capability.RecordDone, Document: next}
}

func (w *world) Check(_ context.Context, command settings.CheckCommand) capability.Recorded {
	w.note("withdraw:" + command.WorkspaceID)
	if w.withdrawing != nil {
		defer w.withdrawing()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if command.Success {
		w.t.Error("not a withdrawal")
	}
	if w.withdraw != capability.RecordDone {
		return capability.Recorded{Status: w.withdraw}
	}
	workspaces := []any{}
	for _, member := range w.held.List("computer.workspaces") {
		folder := member.(*document.Object)
		if folder.Text("workspaceId") == command.WorkspaceID {
			folder = folder.Without("accessCheck")
		}
		workspaces = append(workspaces, folder)
	}
	w.held = revised(w.held).With("computer.workspaces", workspaces)
	return capability.Recorded{Status: capability.RecordDone, Document: w.held}
}

func (w *world) State() capability.ResumeState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

func (w *world) Start(ctx context.Context, repair, resume bool) capability.ResumeAnswer {
	if repair || !resume {
		w.t.Errorf("start repair=%v resume=%v", repair, resume)
	}
	w.note("start")
	if w.start != nil {
		return w.start(ctx)
	}
	w.write(func(d *document.Object) *document.Object {
		return revised(d).With("setup.connect.unavailable", nil).
			With("connectors.secureMcp.runtime", ready().Get("connectors.secureMcp.runtime"))
	})
	w.set(func() { w.state.Running = true })
	return capability.ResumeAnswer{Status: capability.RecordDone}
}

func (w *world) Stop(ctx context.Context) capability.ResumeAnswer {
	w.note("stop")
	if w.stop != nil {
		if answer := w.stop(); !succeeded(answer) {
			return answer
		}
	}
	if ctx.Err() != nil {
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	w.set(func() { w.state.Running = false })
	return stopped
}

// stopped is a confirmed stop.
var stopped = capability.ResumeAnswer{Status: capability.RecordDone}

func (w *world) Verify(ctx context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
	own := ""
	if check.Confirms != nil {
		own = "/own"
	}
	w.note("verify:" + check.WorkspaceID + own)
	if w.verify != nil {
		return w.verify(ctx, check)
	}
	return w.passes(check)
}

func (w *world) passes(check capability.ResumeVerification) capability.ResumeAnswer {
	w.mu.Lock()
	defer w.mu.Unlock()
	if check.Revision != nil && *check.Revision != w.held.Count("revision") {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	w.held = checked(w.held, check.WorkspaceID)
	return capability.ResumeAnswer{Status: capability.RecordDone}
}

func refuses(context.Context) capability.ResumeAnswer {
	return capability.ResumeAnswer{Status: capability.RecordRefused}
}

func (w *world) Identify(context.Context, string) (authority.RootIdentity, bool, error) {
	w.note("measure")
	if w.measuring != nil {
		w.measuring()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.unmeasured {
		return authority.RootIdentity{}, true, nil
	}
	if w.missing {
		return authority.RootIdentity{}, false, errors.New("GONE")
	}
	return authority.RootIdentity{Device: "5", Inode: w.inode}, false, nil
}

func (w *world) Facts() capability.ResumeFacts {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.facts
}

func (w *world) Changed() { w.note("changed") }

// Quiet answers over the same facts that Facts does.
func (w *world) Quiet() (func(), bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.facts.Closed || w.facts.Agent || w.facts.Editing || w.facts.Task || w.configuring {
		return nil, false
	}
	w.standing++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.standing--
	}, true
}

type hold struct {
	w    *world
	name string
}

func (h *hold) Held(context.Context) bool                { return h.Busy() }
func (h *hold) Stands(context.Context) bool              { return h.Busy() }
func (h *hold) Claimed() bool                            { return h.Busy() }
func (h *hold) EndChecks()                               {}
func (h *hold) HoldStart(context.Context) (func(), bool) { return h.Claim() }

func (h *hold) Busy() bool {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return h.w.taken[h.name]
}

func (h *hold) Claim() (func(), bool) {
	if h.w.taking != nil {
		h.w.taking(h.name)
	}
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	if h.w.taken[h.name] || h.w.facts.Closed {
		return nil, false
	}
	h.w.taken[h.name] = true
	h.w.log = append(h.w.log, "hold:"+h.name)
	return func() {
		h.w.mu.Lock()
		defer h.w.mu.Unlock()
		h.w.taken[h.name] = false
		h.w.log = append(h.w.log, "release:"+h.name)
	}, true
}

func (w *world) Ticker(time.Duration) (<-chan time.Time, func()) {
	w.t.Error("no ticker is used")
	return nil, func() {}
}

func (w *world) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	if after != connector.ReverifyDelay {
		w.t.Errorf("a wait of %v", after)
	}
	next := &waiting{fire: make(chan time.Time), live: true}
	w.set(func() {
		w.waits = append(w.waits, next)
		w.log = append(w.log, "wait")
	})
	return next.fire, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !next.live {
			return false
		}
		next.live = false
		w.log = append(w.log, "cancel-wait")
		return true
	}
}

// pending is how many waits are armed.
func (w *world) pending() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	count := 0
	for _, wait := range w.waits {
		if wait.live {
			count++
		}
	}
	return count
}

// armed returns once a wait is armed, which comes after the answer of the run
// that asked for it.
func (w *world) armed() {
	w.t.Helper()
	until(w.t, func() bool { return w.pending() > 0 })
}

// fire ends the pending wait and returns once its run ended.
func (w *world) fire() {
	w.t.Helper()
	w.armed()
	w.mu.Lock()
	var armed *waiting
	for _, wait := range w.waits {
		if wait.live {
			armed, wait.live = wait, false
		}
	}
	w.mu.Unlock()
	if armed == nil {
		w.t.Fatal("no wait is armed")
	}
	select {
	case armed.fire <- time.Time{}:
	case <-time.After(5 * time.Second):
		w.t.Fatal("the wait was not listened for")
	}
	w.idle()
}

func deadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func until(t *testing.T, met func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !met(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not met")
		}
	}
}

// idle returns once every run queued so far has ended and a wait that they
// leave due is armed. The service arms that wait only after its last queued run,
// so Idle alone can return before it, and the event would then land in whatever
// is read next.
func (w *world) idle() {
	w.t.Helper()
	s, due, armed := w.service, false, 0
	s.mu.lock()
	// A run of its own, so that it reads on the service's goroutine what the
	// loop reads right after it.
	turn := s.enqueue(func(uint64) Outcome {
		s.mu.lock()
		suspended, stale := s.suspended, s.armed != s.suspensions
		s.mu.unlock()
		due = !suspended && (s.due == nil || stale) &&
			(s.owed != nil || s.mark != nil && s.mark.pause != nil)
		w.set(func() { armed = len(w.waits) })
		return Skipped
	})
	s.mu.unlock()
	if _, err := await(deadline(w.t), turn); err != nil {
		w.t.Fatal(err)
	}
	if due {
		until(w.t, func() bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			return len(w.waits) > armed
		})
	}
}

func (w *world) close() {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := w.service.Close(ctx, CloseCommand{}); err != nil {
		w.t.Error(err)
	}
}

func launching() LaunchCommand {
	return LaunchCommand{Environment: "preview", BuildEnvironment: "preview", PreviousRunClean: true, Settled: true}
}

func (w *world) launch(change ...func(*LaunchCommand)) Outcome {
	w.t.Helper()
	command := launching()
	for _, edit := range change {
		edit(&command)
	}
	result, err := w.service.Launch(context.Background(), command)
	if err != nil {
		w.t.Error(err)
		return ""
	}
	return result.Outcome
}

func unsettled(command *LaunchCommand) { command.Settled = false }

// answered is one product command's end, with the run it leaves.
func (w *world) answered() {
	w.t.Helper()
	if _, err := w.service.Answered(deadline(w.t), AnsweredCommand{}); err != nil {
		w.t.Fatal(err)
	}
	w.idle()
}

func (w *world) view() connector.FolderCheck {
	w.t.Helper()
	view, err := w.service.View(deadline(w.t), ViewQuery{})
	if err != nil {
		w.t.Fatal(err)
	}
	return view.Check
}

func (w *world) restoring() bool {
	w.t.Helper()
	view, err := w.service.View(deadline(w.t), ViewQuery{})
	if err != nil {
		w.t.Fatal(err)
	}
	return view.Restoring
}

func TestCloseEndsEveryWaitAndNoRunStartsAfterIt(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	if got := w.launch(); got != Waiting || w.pending() != 1 {
		t.Fatalf("%s, %d waits", got, w.pending())
	}
	w.events()
	w.close()
	if w.pending() != 0 {
		t.Fatal("a wait survived Close")
	}
	w.expect("cancel-wait")
	w.set(func() { w.taken["slot"] = false })
	w.answered()
	if got := w.calledOff(CalledOffCommand{WasRunning: true, Before: ready(), Stopped: ready()}); got != Skipped {
		t.Fatal(got)
	}
	w.expect("")
	w.close()
}

// The queued run is one that would start the connector if it ran.
func TestARunQueuedBehindAnotherIsDroppedByClose(t *testing.T) {
	w := compose(t, ready())
	command := drained(w)
	entered, leave := make(chan struct{}), make(chan struct{})
	w.start = func(ctx context.Context) capability.ResumeAnswer {
		close(entered)
		<-leave
		if ctx.Err() == nil {
			t.Error("Close did not cancel the start")
		}
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	launched := make(chan Outcome)
	go func() { launched <- w.launch() }()
	<-entered
	queued := make(chan Outcome)
	go func() { queued <- w.calledOff(command) }()
	until(t, func() bool {
		w.service.mu.lock()
		defer w.service.mu.unlock()
		return len(w.service.queue) == 1
	})
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		w.close()
	}()
	// A context is done before its children are cancelled, and the start runs
	// under a child: Close cancels under mu, so taking it waits for the rest.
	<-w.service.ctx.Done()
	w.service.mu.lock()
	w.service.mu.unlock()
	select {
	case <-closed:
		t.Fatal("Close did not join the run under way")
	default:
	}
	close(leave)
	<-closed
	if first, second := <-launched, <-queued; first != Unknown || second != Skipped {
		t.Fatalf("%s %s", first, second)
	}
	w.expect("start")
}

func TestWaitingEndsWithItsCallerAndTheRunGoesOn(t *testing.T) {
	w := compose(t, older(ready()))
	entered, leave := make(chan struct{}), make(chan struct{})
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		if check.WorkspaceID == "other" {
			close(entered)
			<-leave
		}
		return w.passes(check)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.service.Launch(gone, launching()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-entered
	if _, err := w.service.Idle(gone, IdleQuery{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := w.service.CalledOff(gone, CalledOffCommand{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := w.service.Close(gone, CloseCommand{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(leave)
}

func TestSleepHoldsRunsUntilWake(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 0 })
	w.set(func() { w.taken["slot"] = false })
	if _, err := w.service.Answered(deadline(t), AnsweredCommand{}); err != nil {
		t.Fatal(err)
	}
	asleep, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := w.service.Idle(asleep, IdleQuery{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a run during sleep: %v", err)
	}
	w.expect("cancel-wait")
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	w.idle()
	if events := w.events(); !strings.Contains(events, "verify:other/own") || !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
}

// A wait that a sleep interrupted begins again in full.
func TestWakeArmsTheWaitAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 0 })
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 1 })
	w.expect("cancel-wait wait")
	w.set(func() { w.taken["slot"] = false })
	w.fire()
	if events := w.events(); !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
}

// Suspend and Wake can both come before the goroutine looks: the wait of before
// the sleep still begins again in full.
func TestASleepThatWasNotSeenArmsTheWaitAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	entered, leave := make(chan struct{}), make(chan struct{})
	w.reading = func() {
		w.reading = nil
		close(entered)
		<-leave
	}
	turned := make(chan Outcome)
	go func() { turned <- w.calledOff(CalledOffCommand{}) }()
	<-entered
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	close(leave)
	<-turned
	w.idle()
	w.expect("cancel-wait wait")
	if w.pending() != 1 {
		t.Fatal(w.pending())
	}
}

// The wait may end as the sleep is being told: what expired over a sleep is not
// taken.
func TestAWaitExpiredOverASleepIsNotTaken(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	w.idle()
	w.set(func() { w.taken["slot"] = false })
	w.mu.Lock()
	before := len(w.waits)
	armed := w.waits[before-1]
	w.mu.Unlock()
	// A sleep the goroutine was not woken for.
	w.service.mu.lock()
	w.service.suspensions++
	w.service.mu.unlock()
	select {
	case armed.fire <- time.Time{}:
	case <-time.After(time.Second):
	}
	// Taking what the wait gave is no run, so Idle does not wait for it.
	until(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.waits) > before
	})
	w.idle()
	if events := w.events(); strings.Contains(events, "verify") || !strings.HasSuffix(events, "wait") {
		t.Fatal(events)
	}
}

func TestRunsHappenOneAtATimeInOrder(t *testing.T) {
	w := compose(t, older(ready()))
	var under, most int
	var order []string
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		w.set(func() { under++; most = max(most, under); order = append(order, check.WorkspaceID) })
		time.Sleep(5 * time.Millisecond)
		w.set(func() { under-- })
		return w.passes(check)
	}
	var group sync.WaitGroup
	group.Go(func() { w.launch() })
	for range 3 {
		group.Go(func() {
			if _, err := w.service.Answered(context.Background(), AnsweredCommand{}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	w.idle()
	if most != 1 || !slices.Equal(order, []string{"other", "written"}) {
		t.Fatalf("%d %v", most, order)
	}
}

// The rules read the document the tests write.
func TestTheTestDocumentIsAResumableOne(t *testing.T) {
	saved, err := settings.Restorable(ready())
	if err != nil || !connector.Resumable(saved) {
		t.Fatalf("%+v %v", saved, err)
	}
}
