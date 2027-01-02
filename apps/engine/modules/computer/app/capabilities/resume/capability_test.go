package resume

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/changes"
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
				document.Pair{
					Key:   "buildId",
					Value: build,
				},
				document.Pair{
					Key:   "computerGeneration",
					Value: float64(7),
				},
				document.Pair{
					Key:   "rootIdentity",
					Value: folder.Get("rootIdentity"),
				}))
		}
		workspaces = append(workspaces, folder)
	}
	return revised(d).With("computer.workspaces", workspaces).With("setup.computer", document.New(
		document.Pair{
			Key:   "reachable",
			Value: "reachable",
		},
		document.Pair{
			Key:   "outcomeUnknown",
			Value: false,
		},
		document.Pair{
			Key: "verified",
			Value: document.New(
				document.Pair{
					Key:   "configRevision",
					Value: float64(7),
				},
				document.Pair{
					Key:   "workspaceId",
					Value: id,
				},
				document.Pair{
					Key:   "buildId",
					Value: build,
				}),
		}))
}

// world is every owner around the service, scripted. Its fields are set before
// a run and read after one.
type world struct {
	t       *testing.T
	service *Capability

	mu    sync.Mutex
	held  *document.Object
	log   []string
	facts host.Facts
	state connector.Process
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
	verify   func(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer
	start    func(context.Context) capabilityport.ConnectionAnswer
	stop     func() capabilityport.ConnectionAnswer
	recorded connector.RecordStatus
	withdraw connector.RecordStatus
	// reading runs before a document is answered.
	reading func()
	// measuring runs while the folder is measured, drained and withdrawing
	// behind the write of the drained record and of a withdrawal.
	measuring   func()
	drained     func()
	withdrawing func()
	// taking runs while a hold is being taken: after every look that came before
	// it, before every look under it.
	taking func(name string)

	waits []*timerWait
}

type timerWait struct {
	fire chan time.Time
	live bool
}

func compose(t *testing.T, held *document.Object) *world {
	w := &world{
		t:        t,
		held:     held,
		taken:    map[string]bool{},
		inode:    "98",
		recorded: connector.RecordDone,
		withdraw: connector.RecordDone,
	}
	w.service = New(Deps{
		Now:        func() time.Time { return time.Date(2026, 10, 1, 1, 0, 0, 0, time.UTC) },
		Records:    w,
		Checks:     w,
		Connector:  w,
		Folders:    w,
		Desktop:    w,
		Connection: movement(w.Changed),
		Authority:  &hold{w, "authority"},
		Slot:       &hold{w, "slot"},
		Timers:     w,
		BuildID:    build,
	})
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

// Record writes what a drain publishes, or withdraws the check of a folder.
func (w *world) Record(_ context.Context, change request.Change) connector.Recorded {
	if change.Kind == "check" {
		return w.withdrawn(change)
	}
	w.note("record")
	if w.drained != nil {
		defer w.drained()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.recorded != connector.RecordDone {
		return connector.Recorded{Status: w.recorded}
	}
	next, err := changes.Over(change, w.held)
	if err != nil {
		return connector.Recorded{Status: connector.RecordRefused}
	}
	w.held = next
	return connector.Recorded{
		Status:   connector.RecordDone,
		Document: next,
	}
}

func (w *world) withdrawn(change request.Change) connector.Recorded {
	before := w.document()
	next, err := changes.Over(change, before)
	if err != nil {
		w.t.Error("not a withdrawal", err)
		return connector.Recorded{Status: connector.RecordRefused}
	}
	// The folder is the one whose check the change takes away.
	checks := map[string]bool{}
	for _, member := range next.List("computer.workspaces") {
		folder := member.(*document.Object)
		checks[folder.Text("workspaceId")] = folder.Get("accessCheck") != nil
	}
	workspaceID := ""
	for _, member := range before.List("computer.workspaces") {
		folder := member.(*document.Object)
		if folder.Get("accessCheck") != nil && !checks[folder.Text("workspaceId")] {
			workspaceID += folder.Text("workspaceId")
		}
	}
	w.note("withdraw:" + workspaceID)
	if w.withdrawing != nil {
		defer w.withdrawing()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if workspaceID == "" {
		w.t.Error("not a withdrawal")
	}
	if w.withdraw != connector.RecordDone {
		return connector.Recorded{Status: w.withdraw}
	}
	w.held = next
	return connector.Recorded{
		Status:   connector.RecordDone,
		Document: w.held,
	}
}

func (w *world) State() connector.Process {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

func (w *world) Start(ctx context.Context, asked capabilityport.ConnectionStart) capabilityport.ConnectionAnswer {
	if asked != (capabilityport.ConnectionStart{Resume: true}) {
		w.t.Errorf("start %+v", asked)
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
	return capabilityport.ConnectionAnswer{Status: connector.RecordDone}
}

func (w *world) Drain(ctx context.Context) capabilityport.ConnectionAnswer {
	w.note("stop")
	if w.stop != nil {
		if answer := w.stop(); !succeeded(answer.Status, answer.Code) {
			return answer
		}
	}
	if ctx.Err() != nil {
		return capabilityport.ConnectionAnswer{Status: connector.RecordUnknown}
	}
	w.set(func() { w.state.Running = false })
	return stopped
}

// stopped is a confirmed stop.
var stopped = capabilityport.ConnectionAnswer{Status: connector.RecordDone}

func (w *world) Verify(ctx context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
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

func (w *world) passes(check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	w.mu.Lock()
	defer w.mu.Unlock()
	if check.Revision != nil && *check.Revision != w.held.Count("revision") {
		return capabilityport.ResumeAnswer{
			Status: connector.RecordRefused,
			Code:   "AUTHORITY_CHANGE_IN_PROGRESS",
		}
	}
	w.held = checked(w.held, check.WorkspaceID)
	return capabilityport.ResumeAnswer{Status: connector.RecordDone}
}

func (w *world) Identify(context.Context, string) (*capabilityport.IdentifyResult, error) {
	w.note("measure")
	if w.measuring != nil {
		w.measuring()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.unmeasured {
		return &capabilityport.IdentifyResult{
			Identity: authority.RootIdentity{},
			Unread:   true,
		}, nil
	}
	if w.missing {
		return nil, errors.New("GONE")
	}
	return &capabilityport.IdentifyResult{
		Identity: authority.RootIdentity{
			Device: "5",
			Inode:  w.inode,
		},
	}, nil
}

func (w *world) Facts() host.Facts {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.facts
}

func (w *world) Changed() { w.note("changed") }

// Quiet answers over the same facts that Facts does.
func (w *world) Quiet() func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.facts.Closed || w.facts.Task || w.configuring {
		return nil
	}
	w.standing++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.standing--
	}
}

type hold struct {
	w    *world
	name string
}

func (h *hold) Held(context.Context) bool { return h.Busy() }

func (h *hold) Stands(context.Context) bool { return h.Busy() }

func (h *hold) Claimed() bool { return h.Busy() }

func (h *hold) EndChecks() {}

func (h *hold) HoldStart(context.Context) func() { return h.Claim() }

func (h *hold) Busy() bool {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return h.w.taken[h.name]
}

func (h *hold) Claim() func() {
	if h.w.taking != nil {
		h.w.taking(h.name)
	}
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	if h.w.taken[h.name] || h.w.facts.Closed {
		return nil
	}
	h.w.taken[h.name] = true
	h.w.log = append(h.w.log, "hold:"+h.name)
	return func() {
		h.w.mu.Lock()
		defer h.w.mu.Unlock()
		h.w.taken[h.name] = false
		h.w.log = append(h.w.log, "release:"+h.name)
	}
}

func (w *world) Ticker(time.Duration) (<-chan time.Time, func()) {
	w.t.Error("no ticker is used")
	return nil, func() {}
}

func (w *world) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	if after != connector.ReverifyDelay {
		w.t.Errorf("a wait of %v", after)
	}
	next := &timerWait{
		fire: make(chan time.Time),
		live: true,
	}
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
	var armed *timerWait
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
	s.mu.Lock()
	// A run of its own, so that it reads on the service's goroutine what the
	// loop reads right after it.
	turn := s.enqueue(func(uint64) outcome {
		s.mu.Lock()
		suspended, stale := s.suspended, s.armed != s.suspensions
		s.mu.Unlock()
		due = !suspended && (s.due == nil || stale) &&
			(s.owed != nil || s.mark != nil && s.mark.pause != nil)
		w.set(func() { armed = len(w.waits) })
		return skipped
	})
	s.mu.Unlock()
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
	if err := w.service.Close(ctx); err != nil {
		w.t.Error(err)
	}
}

func (w *world) launch(change ...func(*capabilityport.ConnectionLaunch)) outcome {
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
	return outcome(result)
}

func unsettled(command *capabilityport.ConnectionLaunch) { command.Settled = false }

func (w *world) view() connector.FolderCheck {
	w.t.Helper()
	check := w.service.View(deadline(w.t)).Check
	return check
}

func (w *world) restoring() bool {
	w.t.Helper()
	return w.service.View(deadline(w.t)).Restoring
}

// The rules read the document the tests write.
func TestTheTestDocumentIsAResumableOne(t *testing.T) {
	saved, err := settings.Restorable(ready())
	if err != nil || !connector.Resumable(saved) {
		t.Fatalf("%+v %v", saved, err)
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
	w.service.mu.Lock()
	w.service.suspensions++
	w.service.mu.Unlock()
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

type movement func()

func (f movement) Moved() {
	f()
}

func (movement) Commanded(context.Context, capabilityport.CommandedParams) {}
