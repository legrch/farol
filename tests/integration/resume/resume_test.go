// The Go owner of the resume Farol runs by itself replays what the desktop did,
// as recorded in tests/fixtures/connector-resume-cases.json by
// tests/integration/connector-resume-cases.test.ts: every step must ask the same
// owners in the same order, answer the same outcome, show the same folder check
// and leave the same settings facts. The world around the owner is scripted as
// the recording scripted it.
package resume_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	build   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	runtime = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	at      = "2026-10-01T01:00:00.000Z"
	written = "00000000-0000-4000-8000-000000000002"
	limit   = 10 * time.Second
)

type facts struct {
	Running, Unresolved, Starting, Closed, Agent, Editing, Task, Slot, Authority *bool
	Measured                                                                     json.RawMessage
}

type hook struct {
	On   string
	Call int
	Act  json.RawMessage
}

type script struct {
	Document                              string
	Facts                                 facts
	Verify, Start, Stop, Record, Withdraw []string
	During                                []hook
}

type step struct {
	Do, Write, Environment string
	Settled, Clean         *bool
	Facts                  facts
}

type seen struct {
	Revision    uint64   `json:"revision"`
	Marked      bool     `json:"marked"`
	Runtime     *string  `json:"runtime"`
	Unavailable *string  `json:"unavailable"`
	Checked     []string `json:"checked"`
}

type observed struct {
	Log      []string
	Outcome  *string
	View     json.RawMessage
	Settings seen
}

type row struct {
	Name, Op string
	Input    json.RawMessage
	Observed []observed
	Log      []string
}

// narrower are the rows where Go does less than the desktop did, on purpose:
// the recorded answers of the named steps are replaced by Go's.
var narrower = map[string]map[int]string{
	// The connector is gone and an effect of it is open: nothing confirmed its
	// stop, so it is not recorded as drained and nothing follows from that.
	"drain: the effect turns open behind the measurement": {0: `{"log":["measure","hold:authority","hold:slot",` +
		`"release:slot","release:authority","changed"],"outcome":"check-failed","settings":{"revision":10,"marked":true,` +
		`"runtime":"ready","unavailable":null,"checked":["other","written"]}}`},
	// The owner said Stop while the run was under way: it starts nothing, though
	// the Stop had nothing to write.
	"edit: a Stop that wrote nothing, during the check": {2: `{"log":["measure","hold:authority","hold:slot","stop",` +
		`"record-drained","release:slot","release:authority","verify:other revision=11 confirms=5:98","changed"],` +
		`"view":"checking","settings":{"revision":12,"marked":false,"runtime":"unreachable",` +
		`"unavailable":"CONNECTOR_UPDATE_DRAINED","checked":["other","written"]}}`},
}

func rows(t *testing.T) []row {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-resume-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []row }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	return table.Cases
}

func object(t *testing.T, raw []byte) *document.Object {
	t.Helper()
	value, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, ok := value.(*document.Object)
	if !ok {
		t.Fatalf("not a document: %s", raw)
	}
	return out
}

// desktop is every owner around one service, scripted.
type desktop struct {
	t       *testing.T
	script  script
	service *service.Service

	mu     sync.Mutex
	held   *document.Object
	log    []string
	calls  map[string]int
	flags  map[string]bool
	inode  *authority.RootIdentity
	timers []*timer
	// stopped closes once an owner's Stop taken during a call has been answered.
	stopped chan struct{}
	// beside writes once, behind a folder check's own write and before it is
	// answered.
	beside func()
}

type timer struct {
	fire chan time.Time
	live bool
}

func compose(t *testing.T, held *document.Object, scripted script) *desktop {
	d := &desktop{t: t, held: held, script: scripted, calls: map[string]int{}, flags: map[string]bool{},
		inode: &authority.RootIdentity{Device: "5", Inode: "98"}}
	d.set(scripted.Facts)
	d.begin()
	return d
}

func (d *desktop) begin() {
	d.service = service.New(service.Dependencies{Records: d, Checks: d, Connector: d, Folders: d, Desktop: d,
		Authority: hold{d, "authority"}, Slot: hold{d, "slot"}, Timers: d, BuildID: build})
}

func (d *desktop) close() {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if _, err := d.service.Close(ctx, service.CloseCommand{}); err != nil {
		d.t.Error(err)
	}
}

func (d *desktop) set(change facts) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for name, value := range map[string]*bool{"running": change.Running, "unresolved": change.Unresolved,
		"starting": change.Starting, "closed": change.Closed, "editing": change.Editing,
		"task": change.Task, "slot": change.Slot, "authority": change.Authority} {
		if value != nil {
			d.flags[name] = *value
		}
	}
	// Two rows recorded a working Agent, which no desktop has. It held the run
	// off as an edit under way does, and is replayed as one.
	if change.Agent != nil {
		d.flags["editing"] = *change.Agent
	}
	if change.Measured != nil {
		d.inode = nil
		if err := json.Unmarshal(change.Measured, &d.inode); err != nil {
			d.t.Fatal(err)
		}
	}
}

// Quiet answers over the facts that Facts reads and, as the recorded drain, is
// no step of its own.
func (d *desktop) Quiet() (func(), bool) {
	busy := d.flag("closed") || d.flag("editing") || d.flag("task")
	return func() {}, !busy
}

func (d *desktop) flag(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.flags[name]
}

func (d *desktop) note(event string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, event)
}

func (d *desktop) events() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := append([]string{}, d.log...)
	d.log = nil
	return out
}

func (d *desktop) write(change func(*document.Object) *document.Object) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held = change(d.held)
}

func (d *desktop) Current(context.Context) *document.Object {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.held
}

// answer counts one call and answers its scripted reply; the last one repeats.
func (d *desktop) answer(on string, list []string, or string) (int, string) {
	d.mu.Lock()
	d.calls[on]++
	call := d.calls[on]
	d.mu.Unlock()
	switch {
	case len(list) == 0:
		return call, or
	case call <= len(list):
		return call, list[call-1]
	}
	return call, list[len(list)-1]
}

func (d *desktop) hook(on string, call int) json.RawMessage {
	for _, h := range d.script.During {
		if h.On == on && h.Call == call {
			return h.Act
		}
	}
	return nil
}

// watched says when the owner's Stop has begun to wait.
type watched struct {
	context.Context
	once    *sync.Once
	waiting chan struct{}
}

func (w watched) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

// ownerStop is the owner's Stop around the ordinary command, which leaves the
// settings as the ordinary Stop does. finish runs before the Stop is answered.
func (d *desktop) ownerStop(ctx context.Context, noop bool, view func(), finish func()) {
	if _, err := d.service.Stop(ctx, service.StopCommand{}); err != nil {
		d.t.Error(err)
	}
	if !noop {
		d.mu.Lock()
		d.flags["running"] = false
		d.held = revised(d.held).With("setup.connect.unavailable", nil).With("connectors.secureMcp.runtime", nil)
		d.mu.Unlock()
	}
	view()
	finish()
	if _, err := d.service.Stopped(context.Background(), service.StoppedCommand{}); err != nil {
		d.t.Error(err)
	}
}

// stopDuring is an owner's Stop that arrives while the connector part of a run
// is under way. It returns once the Stop waits, and is answered after the run
// ended.
func (d *desktop) stopDuring() {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	waiting := watched{Context: ctx, once: &sync.Once{}, waiting: make(chan struct{})}
	d.stopped = make(chan struct{})
	done := d.stopped
	go func() {
		defer close(done)
		defer cancel()
		d.ownerStop(waiting, false, func() {}, d.idle)
	}()
	select {
	case <-waiting.waiting:
	case <-time.After(limit):
		d.t.Error("the Stop did not wait")
	}
}

func (d *desktop) during(on string, call int) {
	act := d.hook(on, call)
	if act == nil {
		return
	}
	var owner string
	if json.Unmarshal(act, &owner) == nil {
		d.ownerStop(context.Background(), owner == "noop-stop", func() {}, func() {})
		return
	}
	var change facts
	if err := json.Unmarshal(act, &change); err != nil {
		d.t.Fatal(err)
	}
	d.set(change)
}

func revised(held *document.Object) *document.Object {
	return held.With("revision", float64(held.Count("revision")+1))
}

func short(id string) string {
	if id == written {
		return "written"
	}
	return "other"
}

func folders(held *document.Object, id string, change func(*document.Object) *document.Object) *document.Object {
	out := []any{}
	for _, member := range held.List("computer.workspaces") {
		folder := member.(*document.Object)
		if folder.Text("workspaceId") == id {
			folder = change(folder)
		}
		out = append(out, folder)
	}
	return held.With("computer.workspaces", out)
}

func (d *desktop) Verify(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
	call, reply := d.answer("verify", d.script.Verify, "passed")
	revision, confirms := "-", "-"
	if check.Revision != nil {
		revision = fmt.Sprint(*check.Revision)
	}
	if check.Confirms != nil {
		confirms = check.Confirms.Device + ":" + check.Confirms.Inode
	}
	d.note("verify:" + short(check.WorkspaceID) + " revision=" + revision + " confirms=" + confirms)
	d.during("verify", call)
	if reply == "lost" {
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	if write := d.beside; write != nil {
		d.beside = nil
		defer write()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if reply == "moved" {
		d.held = revised(d.held)
	}
	if check.Revision != nil && *check.Revision != d.held.Count("revision") {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	if reply == "failed" {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "WORKSPACE_DENIED"}
	}
	next := revised(d.held)
	if reply == "second-write" {
		next = revised(next)
	}
	next = folders(next, check.WorkspaceID, func(folder *document.Object) *document.Object {
		return folder.With("accessCheck", object(d.t, []byte(`{"buildId":"`+build+`","computerGeneration":7,`+
			`"verifiedAt":"`+at+`","rootIdentity":{"device":"5","inode":"98"}}`)))
	})
	step := next.At("setup.computer").With("reachable", "reachable").With("needsAction", nil).With("outcomeUnknown", false).
		With("verified", object(d.t, []byte(`{"profile":"preview","configRevision":7,"workspaceId":"`+check.WorkspaceID+
			`","runtimeGeneration":"`+runtime+`","buildId":"`+build+`","protocol":"workspace/v1","verifiedAt":"`+at+`"}`)))
	d.held = next.With("setup.computer", step)
	return capability.ResumeAnswer{Status: capability.RecordDone}
}

// Reread answers the file, which here is what is held.
func (d *desktop) Reread(ctx context.Context) *document.Object { return d.Current(ctx) }

// Owed: no write of this script left an approval unpublished.
func (d *desktop) Owed(context.Context) bool { return false }

func (d *desktop) RecordDrained(context.Context) capability.Recorded {
	_, reply := d.answer("record", d.script.Record, "ok")
	d.note("record-drained")
	if reply != "ok" {
		return capability.Recorded{Status: capability.RecordRefused}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next, err := settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, connector.Stop{Purpose: connector.StopForUpdate}, at)
	})(d.held)
	if err != nil {
		d.t.Error(err)
		return capability.Recorded{Status: capability.RecordRefused}
	}
	d.held = next
	return capability.Recorded{Status: capability.RecordDone, Document: next}
}

func (d *desktop) Check(_ context.Context, command settings.CheckCommand) capability.Recorded {
	_, reply := d.answer("withdraw", d.script.Withdraw, "ok")
	d.note("withdraw:" + short(command.WorkspaceID))
	if command.Success || command.BuildID != build {
		d.t.Errorf("not a withdrawal: %+v", command)
	}
	if reply != "ok" {
		return capability.Recorded{Status: capability.RecordRefused}
	}
	d.write(func(held *document.Object) *document.Object {
		return folders(revised(held), command.WorkspaceID, func(folder *document.Object) *document.Object {
			return folder.Without("accessCheck")
		})
	})
	return capability.Recorded{Status: capability.RecordDone, Document: d.Current(context.Background())}
}

func (d *desktop) State() capability.ResumeState {
	return capability.ResumeState{Running: d.flag("running"), Unresolved: d.flag("unresolved"), Starting: d.flag("starting")}
}

func (d *desktop) Start(ctx context.Context, repair, resume bool) capability.ResumeAnswer {
	call, reply := d.answer("start", d.script.Start, "started")
	d.note(fmt.Sprintf("start repair=%v resume=%v", repair, resume))
	if d.hook("start", call) != nil {
		d.stopDuring()
		select {
		case <-ctx.Done():
			d.note("cancel-start")
		case <-time.After(limit):
			d.t.Error("the start was not cancelled")
		}
		return capability.ResumeAnswer{Status: capability.RecordRefused}
	}
	switch reply {
	case "unknown":
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	case "refused":
		return capability.ResumeAnswer{Status: capability.RecordRefused}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.flags["running"] = true
	d.held = revised(d.held).With("setup.connect.unavailable", nil).With("connectors.secureMcp.runtime",
		object(d.t, []byte(`{"state":"ready","connectorGeneration":3,"computerGeneration":7,"runtimeGeneration":"`+runtime+
			`","buildId":"`+build+`","observedAt":"`+at+`"}`)))
	return capability.ResumeAnswer{Status: capability.RecordDone}
}

func (d *desktop) Stop(context.Context) capability.ResumeAnswer {
	call, reply := d.answer("stop", d.script.Stop, "ok")
	d.note("stop")
	if d.hook("stop", call) != nil {
		d.stopDuring()
	}
	// The rows record a stop which did not confirm, never one that sent nothing.
	if reply != "ok" {
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.flags["running"] = false
	return capability.ResumeAnswer{Status: capability.RecordDone}
}

func (d *desktop) Identify(context.Context, string) (authority.RootIdentity, bool, error) {
	call, _ := d.answer("measure", nil, "")
	d.note("measure")
	d.during("measure", call)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inode == nil {
		return authority.RootIdentity{}, false, errors.New("unmeasured")
	}
	return *d.inode, false, nil
}

func (d *desktop) Facts() capability.ResumeFacts {
	return capability.ResumeFacts{Closed: d.flag("closed"), Editing: d.flag("editing"), Task: d.flag("task")}
}

func (d *desktop) Changed() { d.note("changed") }

type hold struct {
	d    *desktop
	name string
}

// The one hold stands for the authority's reservation and for the connector's
// slot, each asked in its own words.
func (h hold) Held(context.Context) bool                { return h.Busy() }
func (h hold) Stands(context.Context) bool              { return h.Busy() }
func (h hold) Claimed() bool                            { return h.Busy() }
func (h hold) EndChecks()                               {}
func (h hold) HoldStart(context.Context) (func(), bool) { return h.Claim() }

func (h hold) Busy() bool { return h.d.flag(h.name) || h.d.flag("own "+h.name) }

func (h hold) Claim() (func(), bool) {
	// The authority reservation does not know of Quit; the connector's slot does.
	if h.Busy() || h.name == "slot" && h.d.flag("closed") {
		return nil, false
	}
	h.d.mu.Lock()
	h.d.flags["own "+h.name] = true
	h.d.mu.Unlock()
	h.d.note("hold:" + h.name)
	return func() {
		h.d.note("release:" + h.name)
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		h.d.flags["own "+h.name] = false
	}, true
}

func (d *desktop) Timer(after time.Duration) (<-chan time.Time, func() bool) {
	if after != 30*time.Second {
		d.t.Errorf("a wait of %v", after)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := &timer{fire: make(chan time.Time), live: true}
	d.timers = append(d.timers, next)
	d.log = append(d.log, "wait")
	return next.fire, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		if !next.live {
			return false
		}
		next.live = false
		d.log = append(d.log, "cancel-wait")
		return true
	}
}

func (d *desktop) Ticker(time.Duration) (<-chan time.Time, func()) {
	d.t.Error("no ticker is used")
	return nil, func() {}
}

func (d *desktop) idle() {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if _, err := d.service.Idle(ctx, service.IdleQuery{}); err != nil {
		d.t.Error(err)
	}
}

// view is what a command's reply tells the window.
func (d *desktop) view() json.RawMessage {
	answer, err := d.service.View(context.Background(), service.ViewQuery{})
	if err != nil {
		d.t.Fatal(err)
	}
	if answer.Check == "" {
		return json.RawMessage("null")
	}
	return json.RawMessage(`"` + answer.Check + `"`)
}

func (d *desktop) edit(write string) {
	switch write {
	case "mark":
		d.write(func(held *document.Object) *document.Object {
			step := held.At("setup.computer").With("reachable", "unknown").With("verified", nil).
				With("needsAction", "Farol is checking folder access.").With("outcomeUnknown", true)
			return revised(held).With("setup.computer", step)
		})
	case "edit":
		d.edit("mark")
		d.write(func(held *document.Object) *document.Object {
			return held.With("computer.pendingEdit", object(d.t, []byte(`{"operationId":"00000000-0000-4000-8000-0000000000ee",`+
				`"workspaceId":"`+written+`","relativePath":"notes/a.txt","computerGeneration":7,"submittedAt":"`+at+`"}`)))
		})
	case "acknowledge":
		d.write(func(held *document.Object) *document.Object { return revised(held).With("computer.pendingEdit", nil) })
	case "end-mark":
		d.write(func(held *document.Object) *document.Object {
			return revised(held).With("setup.computer.outcomeUnknown", false)
		})
	case "check":
		d.Verify(context.Background(), capability.ResumeVerification{WorkspaceID: written})
	}
}

// run makes one step and answers what was seen of it.
func (d *desktop) run(s step) observed {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var out observed
	d.stopped = nil
	switch s.Do {
	case "launch":
		environment := s.Environment
		if environment == "" {
			environment = "preview"
		}
		result, err := d.service.Launch(ctx, service.LaunchCommand{Environment: environment, BuildEnvironment: "preview",
			PreviousRunClean: s.Clean == nil || *s.Clean, Settled: s.Settled == nil || *s.Settled})
		if err != nil {
			d.t.Fatal(err)
		}
		out.Outcome = new(string(result.Outcome))
	case "command":
		d.edit(s.Write)
		out.View = d.view()
		if _, err := d.service.Answered(ctx, service.AnsweredCommand{}); err != nil {
			d.t.Fatal(err)
		}
	case "stop":
		d.ownerStop(ctx, false, func() { out.View = d.view() }, func() {})
	case "supersede":
		if _, err := d.service.Supersede(ctx, service.SupersedeCommand{}); err != nil {
			d.t.Fatal(err)
		}
	case "set":
		d.set(s.Facts)
	case "restart":
		d.close()
		d.events()
		d.begin()
	case "fire":
		d.mu.Lock()
		var armed *timer
		for _, candidate := range d.timers {
			if candidate.live {
				armed = candidate
			}
		}
		if armed != nil {
			armed.live = false
			d.log = append(d.log, "fire")
		}
		d.mu.Unlock()
		if armed != nil {
			select {
			case armed.fire <- time.Time{}:
			case <-time.After(limit):
				d.t.Fatal("the wait was not listened for")
			}
		}
	default:
		d.t.Fatalf("unknown step %q", s.Do)
	}
	d.idle()
	if d.stopped != nil {
		<-d.stopped
		d.idle()
	}
	out.Log = d.events()
	out.Settings = d.settingsSeen()
	return out
}

func (d *desktop) settingsSeen() seen {
	held := d.Current(context.Background())
	out := seen{Revision: held.Count("revision"), Marked: held.Flag("setup.computer.outcomeUnknown"), Checked: []string{}}
	if state, ok := held.Get("connectors.secureMcp.runtime.state").(string); ok {
		out.Runtime = &state
	}
	if reason, ok := held.Get("setup.connect.unavailable").(string); ok {
		out.Unavailable = &reason
	}
	for _, member := range held.List("computer.workspaces") {
		if folder := member.(*document.Object); folder.Get("accessCheck") != nil {
			out.Checked = append(out.Checked, short(folder.Text("workspaceId")))
		}
	}
	return out
}

func session(t *testing.T, r row) {
	var input struct {
		Script   script
		Steps    []step
		Document json.RawMessage
	}
	if err := json.Unmarshal(r.Input, &input); err != nil {
		t.Fatal(err)
	}
	d := compose(t, object(t, input.Document), input.Script)
	defer d.close()
	if len(input.Steps) != len(r.Observed) {
		t.Fatal("a step without its answer")
	}
	for step, other := range narrower[r.Name] {
		var answer observed
		if err := json.Unmarshal([]byte(other), &answer); err != nil {
			t.Fatal(err)
		}
		if reflect.DeepEqual(answer, r.Observed[step]) {
			t.Fatal("the desktop answered the same: the difference is gone")
		}
		r.Observed[step] = answer
	}
	for at, s := range input.Steps {
		got, want := d.run(s), r.Observed[at]
		if want.Log == nil {
			want.Log = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			gotText, _ := json.Marshal(got)
			wantText, _ := json.Marshal(want)
			t.Fatalf("step %d (%s %s)\n got %s\nwant %s", at, s.Do, s.Write, gotText, wantText)
		}
	}
}

func update(t *testing.T, r row) {
	var input struct {
		WasRunning, Quit         bool
		Before, Stopped, Current json.RawMessage
	}
	if err := json.Unmarshal(r.Input, &input); err != nil {
		t.Fatal(err)
	}
	d := compose(t, object(t, input.Current), script{})
	defer d.close()
	d.set(facts{Closed: &input.Quit})
	command := service.CalledOffCommand{WasRunning: input.WasRunning,
		Before: object(t, input.Before), Stopped: object(t, input.Stopped)}
	for range 2 {
		if _, err := d.service.CalledOff(context.Background(), command); err != nil {
			t.Fatal(err)
		}
	}
	if got := d.events(); !slices.Equal(got, r.Log) {
		t.Fatalf("got %v want %v", got, r.Log)
	}
}

func TestTheResumeAnswersAsTheDesktopDid(t *testing.T) {
	ran, named := map[string]int{}, map[string]bool{}
	for _, r := range rows(t) {
		named[r.Name] = true
		ran[r.Op]++
		switch r.Op {
		case "session":
			t.Run(r.Name, func(t *testing.T) { session(t, r) })
		case "update":
			t.Run(r.Name, func(t *testing.T) { update(t, r) })
		case "own":
			// The rule over two documents is replayed where it lives, in
			// apps/engine/modules/computer/domain/settings.
		default:
			t.Fatalf("unknown row %q", r.Op)
		}
	}
	if ran["session"] < 55 || ran["update"] < 7 || ran["own"] < 100 {
		t.Fatal(ran)
	}
	for name := range narrower {
		if !named[name] {
			t.Fatal("no such row:", name)
		}
	}
}

// ruled is the change of one recorded command by the rule it names.
func ruled(t *testing.T, command string) settings.Change {
	t.Helper()
	value, err := document.Decode([]byte(command))
	read, _ := value.(*document.Object)
	if err != nil || read == nil {
		t.Fatal(command, err)
	}
	change, err := policy.Change(read.Text("kind"), read.Text("now"), read.At("input"))
	if err != nil {
		t.Fatal(command, err)
	}
	return change
}

// rule is one change of the saved document by the rules its owner applies.
func rule(t *testing.T, commands ...string) func(*document.Object) *document.Object {
	return func(held *document.Object) *document.Object {
		t.Helper()
		for _, command := range commands {
			next, err := ruled(t, command)(held)
			if err != nil || next.Count("revision") == held.Count("revision") {
				t.Fatal(command, "changed nothing", err)
			}
			held = next
		}
		return held
	}
}

// The one-write rule belongs to the checks before a plain resume. After the
// check of a mark the saved drained runtime decides: the connection Farol
// stopped itself comes back beside any write that leaves that drain standing,
// under the present connector and Computer generations.
func TestAWriteBesideTheCheckOfAMarkIsDecidedByTheDrainedRuntime(t *testing.T) {
	var marked *document.Object
	for _, r := range rows(t) {
		if r.Name == "mark: owed, checked and started at launch" {
			var input struct{ Document json.RawMessage }
			if err := json.Unmarshal(r.Input, &input); err != nil {
				t.Fatal(err)
			}
			marked = object(t, input.Document)
		}
	}
	if marked == nil {
		t.Fatal("the marked row is gone")
	}
	for name, row := range map[string]struct {
		starts bool
		write  func(*document.Object) *document.Object
	}{
		"a preference": {true, func(held *document.Object) *document.Object {
			return revised(held).With("general.activityDetail", "full")
		}},
		"a folder's access": {false, rule(t, `{"kind":"access","input":{"workspaceId":"`+written+`","access":"read"}}`)},
		"a folder removed":  {false, rule(t, `{"kind":"remove","input":{"workspaceId":"00000000-0000-4000-8000-000000000003"}}`)},
		"a folder added": {false, rule(t, `{"kind":"add","input":{"id":"00000000-0000-4000-8000-000000000004",`+
			`"home":"/home","root":"/approved/third","label":"third","access":"read",`+
			`"rootIdentity":{"device":"5","inode":"97"}}}`)},
		"the connector":   {false, rule(t, `{"kind":"selectTunnel","input":{"tunnelId":"tunnel_other"}}`)},
		"its key removed": {false, rule(t, `{"kind":"recordCredential","input":{"credential":"missing"}}`)},
		"its key replaced": {false, func(held *document.Object) *document.Object {
			held = rule(t, `{"kind":"beginCredential","input":{}}`)(held)
			return rule(t, fmt.Sprintf(`{"kind":"completeCredential","input":{"tunnelId":"tunnel_fixture",`+
				`"generation":%d,"revision":%d}}`, held.Count("connectors.secureMcp.generation"), held.Count("revision")))(held)
		}},
		"an owner's Stop": {false, rule(t, `{"kind":"publishStop","now":"`+at+`","input":{"purpose":"stop"}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			running := true
			d := compose(t, marked, script{Facts: facts{Running: &running}})
			defer d.close()
			d.beside = func() { d.write(row.write) }
			result, err := d.service.Launch(context.Background(), service.LaunchCommand{Environment: "preview",
				BuildEnvironment: "preview", PreviousRunClean: true, Settled: true})
			if err != nil {
				t.Fatal(err)
			}
			events := d.events()
			if !slices.Contains(events, "stop") || !slices.Contains(events, "record-drained") || d.beside != nil {
				t.Fatal(events)
			}
			want := service.Passed
			if row.starts {
				want = service.Started
			}
			if result.Outcome != want || slices.Contains(events, "start repair=false resume=true") != row.starts {
				t.Fatal(result.Outcome, events)
			}
		})
	}
}
