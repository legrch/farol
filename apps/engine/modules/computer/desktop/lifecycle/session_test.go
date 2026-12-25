//go:build darwin || linux

package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

var (
	ctx = context.Background()
	a   = strings.Repeat("a", 64)
	b   = strings.Repeat("b", 64)
)

// product is the owners of one launch root as the core composes them.
type product struct {
	root     string
	lifetime *app.Service
	fence    *fence.Service
}

func compose(t *testing.T) *product {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := files.New(root)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := markers.New(root)
	if err != nil {
		t.Fatal(err)
	}
	raised := fence.New(store, time.Now)
	lifetime, err := app.New(repo, fence.Borrow(raised))
	if err != nil {
		t.Fatal(err)
	}
	return &product{root, lifetime, raised}
}

// seen is the revision a desktop that is up to date carries.
func (p *product) seen(t *testing.T) app.Revision {
	t.Helper()
	now, err := p.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return now.Revision
}

func (p *product) prepare(t *testing.T, digest string) {
	t.Helper()
	if _, err := p.lifetime.Prepare(ctx, app.PrepareCommand{Digest: digest, Seen: p.seen(t)}); err != nil {
		t.Fatal(err)
	}
}

func (p *product) stop(t *testing.T) {
	t.Helper()
	if _, err := p.lifetime.Stop(ctx, app.StopCommand{}); err != nil {
		t.Fatal(err)
	}
}

func (p *product) confirm() error {
	now, err := p.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		return err
	}
	_, err = p.lifetime.Confirm(ctx, app.ConfirmCommand{Seen: now.Revision, Patience: 20 * time.Millisecond})
	return err
}

func (p *product) raise() error {
	_, err := p.fence.Raise(ctx, fence.RaiseCommand{Operation: execution.Operation{ID: "summary", Task: "task"}})
	return err
}

// instances counts the member markers on disk.
func (p *product) instances(t *testing.T) int {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(p.root, "mcp-lifecycle", "active-*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// connection is one connection over a shared effect whose calls can be held.
type connection struct {
	methods       map[string]envelope.Method
	end           func()
	calls, logged int
	// held is closed by a test to let a held call return.
	entered, held chan struct{}
}

func connect(owners Members) *connection {
	c := &connection{}
	shared := map[string]envelope.Method{
		"computer.workspace.write": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			c.calls++
			if c.held != nil {
				close(c.entered)
				<-c.held
			}
			return &envelope.Outcome{Status: "ok"}, nil
		}},
		"computer.process.start": {Concurrent: true, Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			return &envelope.Outcome{Status: "ok"}, nil
		}},
		"operation.log.append": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			c.logged++
			return &envelope.Outcome{Status: "ok"}, nil
		}},
	}
	c.methods, c.end = owners.Session(shared)
	return c
}

func (p *product) connect() *connection {
	return connect(Members{Lifetime: p.lifetime, Fence: p.fence})
}

// call answers "status code" of one call.
func (c *connection) call(t *testing.T, name, operation string, body any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Error(err)
		return ""
	}
	out, err := c.methods[name].Handle(ctx, envelope.Request{RequestID: "request", OperationID: operation, Body: raw})
	if err != nil || out == nil {
		t.Errorf("%s: %v", name, err)
		return ""
	}
	return strings.TrimSpace(out.Status + " " + out.Code)
}

func (c *connection) write(t *testing.T) string {
	return c.call(t, "computer.workspace.write", "operation-write", struct{}{})
}

func (c *connection) join(t *testing.T, digest string) string {
	return c.call(t, "computer.member.join", "", map[string]any{"digest": digest})
}

func (c *connection) leave(t *testing.T, unresolved bool) string {
	return c.call(t, "computer.member.leave", "", map[string]any{"effectsUnresolved": unresolved})
}

// hold starts a write and returns once it is under way. The returned function
// lets it end and answers its outcome.
func (c *connection) hold(t *testing.T) func() string {
	t.Helper()
	c.entered, c.held = make(chan struct{}), make(chan struct{})
	answered := make(chan string, 1)
	go func() { answered <- c.write(t) }()
	<-c.entered
	return func() string {
		close(c.held)
		outcome := <-answered
		c.held = nil
		return outcome
	}
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestAConnectionServesNothingBeforeItJoinedOrAfterItLeft(t *testing.T) {
	p := compose(t)
	c := p.connect()
	unjoined := "refused COMPUTER_MCP_MEMBER_UNJOINED"
	refused := func() {
		t.Helper()
		expect(t, c.write(t), unjoined)
		expect(t, c.call(t, "computer.process.start", "operation-start", struct{}{}), unjoined)
		expect(t, c.call(t, "operation.log.append", "", struct{}{}), unjoined)
		expect(t, c.call(t, "computer.member.observe", "", struct{}{}), unjoined)
		if c.calls != 0 || c.logged != 0 {
			t.Fatal("a refused call reached its owner")
		}
	}
	refused()
	expect(t, c.leave(t, false), unjoined)
	expect(t, c.join(t, a), "refused COMPUTER_MCP_LIFECYCLE_UNPREPARED")
	refused()
	p.prepare(t, a)
	expect(t, c.join(t, a), "ok")
	expect(t, c.join(t, a), "refused COMPUTER_MCP_MEMBER_JOINED")
	expect(t, c.write(t), "ok")
	expect(t, c.call(t, "operation.log.append", "", struct{}{}), "ok")
	if p.instances(t) != 1 {
		t.Fatal("one connection is one member")
	}
	expect(t, c.leave(t, false), "ok")
	if p.instances(t) != 0 {
		t.Fatal("a member that left keeps no marker")
	}
	c.calls, c.logged = 0, 0
	refused()
	expect(t, c.join(t, a), "refused COMPUTER_MCP_MEMBER_JOINED")
	c.end()
}

func TestAStaleDigestCannotJoin(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	p.prepare(t, b)
	expect(t, p.connect().join(t, a), "refused COMPUTER_MCP_LIFECYCLE_REVOKED")
	expect(t, p.connect().join(t, b), "ok")
}

// A raise waits for no effect: it is refused while one runs, and an effect
// during a phase is refused with the code the tool always answered.
func TestEveryToolCallRunsInsideTheFence(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect()
	expect(t, c.join(t, a), "ok")
	done := c.hold(t)
	if err := p.raise(); !errors.Is(err, execution.ErrBusy) {
		t.Fatal("a phase was raised under an effect", err)
	}
	expect(t, done(), "ok")
	if err := p.raise(); err != nil {
		t.Fatal(err)
	}
	expect(t, c.write(t), "refused COMPUTER_SUMMARY_PHASE_ACTIVE")
	if c.calls != 1 {
		t.Fatal("a fenced call reached its owner")
	}
	expect(t, c.call(t, "operation.log.append", "", struct{}{}), "ok")
}

// Only the records of a member's own work pass a raised fence. A lookup in the
// operations log runs its authorizer and its search inside it.
func TestOnlyTheRecordsOfAMembersWorkPassTheFence(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	answered := map[string]int{}
	shared := map[string]envelope.Method{}
	for _, name := range []string{"operation.log.append", "operation.log.labels", "operation.log.flush", "operation.log.lookup"} {
		shared[name] = envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			answered[name]++
			return &envelope.Outcome{Status: "ok"}, nil
		}}
	}
	c := &connection{}
	c.methods, c.end = Members{Lifetime: p.lifetime, Fence: p.fence}.Session(shared)
	expect(t, c.join(t, a), "ok")
	if err := p.raise(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"operation.log.append", "operation.log.labels", "operation.log.flush"} {
		expect(t, c.call(t, name, "", struct{}{}), "ok")
	}
	expect(t, c.call(t, "operation.log.lookup", "", struct{}{}), "refused COMPUTER_SUMMARY_PHASE_ACTIVE")
	if answered["operation.log.lookup"] != 0 {
		t.Fatal("a lookup ran under a raised fence")
	}
	if _, err := p.fence.Lower(ctx, fence.LowerCommand{OperationID: "summary"}); err != nil {
		t.Fatal(err)
	}
	expect(t, c.call(t, "operation.log.lookup", "", struct{}{}), "ok")
	if answered["operation.log.lookup"] != 1 {
		t.Fatal("a lookup did not run once the fence was down", answered)
	}
}

func TestAStopIsNotConfirmedUnderAnEffectAndIsAfterIt(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect()
	expect(t, c.join(t, a), "ok")
	done := c.hold(t)
	p.stop(t)
	out, err := c.methods["computer.member.observe"].Handle(ctx, envelope.Request{RequestID: "request", Body: []byte("{}")})
	if err != nil || out.Status != "ok" || string(out.Data) != `{"stopping":true}` {
		t.Fatal("the Stop did not reach the member", out, err)
	}
	expect(t, c.leave(t, false), "refused COMPUTER_MCP_MEMBER_BUSY")
	if err := p.confirm(); err == nil {
		t.Fatal("a Stop was confirmed under an effect")
	}
	// The effect ran, and the Stop that overtook it leaves that unsaid.
	expect(t, done(), "unknown COMPUTER_MCP_STOPPING")
	expect(t, c.write(t), "refused COMPUTER_MCP_STOPPING")
	if c.calls != 1 {
		t.Fatal("a call of a stopped member reached its owner")
	}
	if err := p.confirm(); err == nil {
		t.Fatal("a Stop was confirmed over a joined member")
	}
	expect(t, c.leave(t, false), "ok")
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
}

// A handler that still has something to send sees a Stop raised after it was
// admitted.
func TestAHandlerSeesAStopRaisedUnderIt(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	var before, after bool
	c := &connection{}
	c.methods, c.end = Members{Lifetime: p.lifetime, Fence: p.fence}.Session(map[string]envelope.Method{
		"computer.workspace.write": {Handle: func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
			stopped := envelope.StopOf(ctx)
			before = stopped(ctx)
			p.stop(t)
			after = stopped(ctx)
			return &envelope.Outcome{Status: "ok"}, nil
		}},
	})
	expect(t, c.join(t, a), "ok")
	expect(t, c.write(t), "unknown COMPUTER_MCP_STOPPING")
	if before || !after {
		t.Fatal("the Stop under the call", before, after)
	}
}

// A member asks for its watch again and again, so it is often sent while a call
// that runs alone is under way. Over the connection's own wire the Stop answers
// it all the same, before that call has ended, and the call is answered after.
func TestAMemberHearsAStopOverItsWireUnderACallThatRunsAlone(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect()
	c.entered, c.held = make(chan struct{}), make(chan struct{})
	server, err := desktopserver.New(desktopserver.Config{BuildID: "build", ProfileID: "profile", Generation: "core", Methods: c.methods})
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := net.Pipe()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, theirs, theirs) }()
	defer func() {
		_ = ours.Close()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	if err := ours.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sent := 0
	send := func(method, operation, body string, bound *wire.Context) string {
		t.Helper()
		sent++
		call := wire.Request{Jsonrpc: "2.0", Id: "desktop-call:00000000-0000-4000-8000-000000000001:" + strconv.Itoa(sent),
			Method: method, Params: wire.Call{Context: bound, Body: json.RawMessage(body)}}
		if operation != "" {
			call.Params.OperationId = &operation
		}
		raw, err := json.Marshal(call)
		if err == nil {
			err = ipc.WriteFrame(ours, raw)
		}
		if err != nil {
			t.Fatal(method, err)
		}
		return call.Id
	}
	answered := func(id string) string {
		t.Helper()
		var got wire.Response
		raw, err := ipc.ReadFrame(ours)
		if err == nil {
			err = json.Unmarshal(raw, &got)
		}
		if err != nil || got.Result == nil || got.Result.RequestId != id {
			t.Fatalf("the answer of %s: %v %s", id, err, raw)
		}
		code := ""
		if got.Result.Code != nil {
			code = *got.Result.Code
		}
		return strings.TrimSpace(got.Result.Status + " " + code + " " + string(got.Result.Data))
	}
	bound := &wire.Context{ProfileId: "profile", BackendGeneration: "core"}
	answered(send("core.handshake", "", fmt.Sprintf(`{"protocolMajor":%d,"protocolMinor":%d,"buildId":"build","profileId":"profile"}`, wire.ProtocolMajor, wire.ProtocolMinor), nil))
	expect(t, answered(send("computer.member.join", "", `{"digest":"`+a+`"}`, bound)), "ok  {}")
	write := send("computer.workspace.write", "operation-write", `{}`, bound)
	<-c.entered
	watch := send("computer.member.observe", "", `{}`, bound)
	p.stop(t)
	expect(t, answered(watch), `ok  {"stopping":true}`)
	close(c.held)
	expect(t, answered(write), "unknown COMPUTER_MCP_STOPPING")
	expect(t, answered(send("computer.member.leave", "", `{"effectsUnresolved":true}`, bound)), "ok  {}")
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
}

// held starts a search that runs until its context ends, over a joined member
// of these owners, and returns once it is under way.
func held(t *testing.T, owners Members) (*connection, <-chan string) {
	t.Helper()
	entered := make(chan struct{})
	c := &connection{}
	c.methods, c.end = owners.Session(map[string]envelope.Method{
		"computer.workspace.search": {Handle: func(call context.Context, _ envelope.Request) (*envelope.Outcome, error) {
			close(entered)
			<-call.Done()
			return &envelope.Outcome{Status: "ok"}, nil
		}},
	})
	expect(t, c.join(t, a), "ok")
	answered := make(chan string, 1)
	go func() { answered <- c.call(t, "computer.workspace.search", "", struct{}{}) }()
	<-entered
	return c, answered
}

func ended(t *testing.T, answered <-chan string, want string) {
	t.Helper()
	select {
	case got := <-answered:
		expect(t, got, want)
	case <-time.After(5 * time.Second):
		t.Fatal("the call outlived the Stop")
	}
}

// A search reads only, so a Stop does not wait for it: its context ends and
// what it says is not given out.
func TestAStopEndsASearchUnderWay(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c, answered := held(t, Members{Lifetime: p.lifetime, Fence: p.fence})
	p.stop(t)
	ended(t, answered, "refused COMPUTER_MCP_STOPPING")
	expect(t, c.leave(t, false), "ok")
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
}

// A call that settles is told of a Stop and ends by itself, its context intact. A
// change says what became of it; what a read found is not given out.
func TestAStopIsToldToACallThatSettles(t *testing.T) {
	for operation, want := range map[string]string{"operation": "refused TASK_NOT_SENT", "": "unknown COMPUTER_MCP_STOPPING"} {
		p := compose(t)
		p.prepare(t, a)
		c, entered := &connection{}, make(chan struct{})
		c.methods, c.end = Members{Lifetime: p.lifetime, Fence: p.fence}.Session(map[string]envelope.Method{
			"task.handoff.create": {Settles: true, Handle: func(call context.Context, r envelope.Request) (*envelope.Outcome, error) {
				close(entered)
				<-r.Ending
				if call.Err() != nil {
					t.Error("the call was cut")
				}
				return &envelope.Outcome{Status: "refused", Code: "TASK_NOT_SENT"}, nil
			}},
		})
		expect(t, c.join(t, a), "ok")
		answered := make(chan string, 1)
		go func() { answered <- c.call(t, "task.handoff.create", operation, struct{}{}) }()
		<-entered
		p.stop(t)
		ended(t, answered, want)
		expect(t, c.call(t, "task.handoff.create", operation, struct{}{}), "refused COMPUTER_MCP_STOPPING")
		expect(t, c.leave(t, false), "ok")
		if err := p.confirm(); err != nil {
			t.Fatal(err)
		}
	}
}

// Another owner of the launch root says its Stop only through the marker.
func TestAStopOfAnotherOwnerEndsASearchUnderWay(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c, answered := held(t, Members{Lifetime: p.lifetime, Fence: p.fence})
	repo, err := markers.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	other, err := app.New(repo, fence.Borrow(p.fence))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Stop(ctx, app.StopCommand{}); err != nil {
		t.Fatal(err)
	}
	ended(t, answered, "refused COMPUTER_MCP_STOPPING")
	expect(t, c.leave(t, false), "ok")
}

// The refusal of a stopped search does not hide that the fence was not given up.
func TestAStoppedSearchStillSaysThatTheFenceWasNotGivenUp(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	_, answered := held(t, Members{Lifetime: p.lifetime, Fence: unreleased{}})
	p.stop(t)
	ended(t, answered, "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
}

func TestAConnectionThatEndsWithoutLeavingKeepsItsMarker(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect()
	expect(t, c.join(t, a), "ok")
	p.stop(t)
	if err := p.confirm(); err == nil {
		t.Fatal("a Stop was confirmed over a joined member")
	}
	c.end()
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
	if p.instances(t) != 1 {
		t.Fatal("a member that crashed leaves its marker")
	}
	// A connection that never joined ends without one.
	p.connect().end()
	if p.instances(t) != 1 {
		t.Fatal("an unjoined connection left a marker")
	}
}

// A waiting read is bounded, and a Stop of this or another owner answers it.
func TestAWaitingReadAnswersAStop(t *testing.T) {
	read := func(c *connection, within context.Context) <-chan string {
		answered := make(chan string, 1)
		go func() {
			out, err := c.methods["computer.member.observe"].Handle(within, envelope.Request{RequestID: "request", Body: []byte("{}")})
			if err != nil {
				t.Error(err)
				answered <- ""
				return
			}
			answered <- strings.TrimSpace(out.Status + " " + out.Code + " " + string(out.Data))
		}()
		return answered
	}
	member := func(wait time.Duration) (*product, *connection) {
		t.Helper()
		p := compose(t)
		p.prepare(t, a)
		c := connect(Members{Lifetime: p.lifetime, Fence: p.fence, Patience: wait})
		expect(t, c.join(t, a), "ok")
		return p, c
	}
	_, brief := member(10 * time.Millisecond)
	expect(t, <-read(brief, ctx), `ok  {"stopping":false}`)

	// Longer than this test may run: only the Stop can answer.
	p, patient := member(time.Hour)
	waiting := read(patient, ctx)
	time.Sleep(50 * time.Millisecond)
	p.stop(t)
	expect(t, <-waiting, `ok  {"stopping":true}`)
	expect(t, <-read(patient, ctx), `ok  {"stopping":true}`)

	p, patient = member(time.Hour)
	repo, err := markers.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	other := &product{root: p.root}
	if other.lifetime, err = app.New(repo, fence.Borrow(p.fence)); err != nil {
		t.Fatal(err)
	}
	waiting = read(patient, ctx)
	other.stop(t)
	expect(t, <-waiting, `ok  {"stopping":true}`)

	_, patient = member(time.Hour)
	abandoned, cancel := context.WithCancel(ctx)
	cancel()
	if got := <-read(patient, abandoned); !strings.HasPrefix(got, "refused ") {
		t.Fatal("an abandoned read said there is no Stop", got)
	}
}

// kept is a root whose departures cannot be recorded.
type kept struct {
	*markers.Repo
	unmark, sync bool
}

func (k kept) Unmark(name string) error {
	if k.unmark {
		return errDisk
	}
	return k.Repo.Unmark(name)
}

func (k kept) Sync() error {
	if k.sync {
		return errDisk
	}
	return k.Repo.Sync()
}

func TestAnEndedConnectionGivesTheLifetimeUpWhateverWasRecorded(t *testing.T) {
	for name, fail := range map[string]struct {
		unmark, sync, leaves bool
		answer               string
	}{
		"a leave whose marker stays":    {unmark: true, leaves: true, answer: "refused COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		"a leave that is not synced":    {sync: true, leaves: true, answer: "unknown COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
		"a crash that cannot be synced": {sync: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := compose(t)
			p.prepare(t, a)
			repo, err := markers.New(p.root)
			if err != nil {
				t.Fatal(err)
			}
			lifetime, err := app.New(kept{repo, fail.unmark, fail.sync}, fence.Borrow(p.fence))
			if err != nil {
				t.Fatal(err)
			}
			c := connect(Members{Lifetime: lifetime, Fence: p.fence})
			expect(t, c.join(t, a), "ok")
			p.stop(t)
			if fail.leaves {
				expect(t, c.leave(t, false), fail.answer)
				if err := p.confirm(); !errors.Is(err, domain.ErrMember) {
					t.Fatal("a member that is still connected was not waited for", err)
				}
			}
			c.end()
			if err := p.confirm(); err != nil {
				t.Fatal("the ended connection kept the lifetime", err)
			}
			if fail.unmark && p.instances(t) != 1 {
				t.Fatal("the history of the member is gone")
			}
		})
	}
}

// unread is a lifetime whose markers cannot be read.
type unread struct{ *app.Service }

var errDisk = errors.New("disk")

func (unread) Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error) {
	return nil, errDisk
}

func TestAMarkerThatCannotBeReadCountsAsAStop(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := connect(Members{Lifetime: unread{p.lifetime}, Fence: p.fence})
	expect(t, c.join(t, a), "ok")
	expect(t, c.write(t), "refused COMPUTER_MCP_STOPPING")
	if c.calls != 0 {
		t.Fatal("the call reached its owner")
	}
	if out, err := c.methods["computer.member.observe"].Handle(ctx, envelope.Request{RequestID: "request", Body: []byte("{}")}); err == nil {
		t.Fatal("a read that failed said something", out)
	}
}

// waited admits only once it is let, so that something happens meanwhile.
type waited struct {
	*fence.Service
	asked, let chan struct{}
}

func (w waited) Acquire(c context.Context, cmd fence.AcquireCommand) (*fence.AcquireResult, error) {
	close(w.asked)
	<-w.let
	return w.Service.Acquire(c, cmd)
}

func TestAStopDuringTheWaitForTheFenceDispatchesNothing(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	admission := waited{p.fence, make(chan struct{}), make(chan struct{})}
	c := connect(Members{Lifetime: p.lifetime, Fence: admission})
	expect(t, c.join(t, a), "ok")
	answered := make(chan string, 1)
	go func() { answered <- c.write(t) }()
	<-admission.asked
	p.stop(t)
	close(admission.let)
	expect(t, <-answered, "refused COMPUTER_MCP_STOPPING")
	if c.calls != 0 {
		t.Fatal("a call was dispatched under a Stop")
	}
	if drained, err := p.fence.Drain(ctx, fence.DrainCommand{}); err != nil {
		t.Fatal("the admission was kept", err)
	} else if err := drained.Lock.Release(); err != nil {
		t.Fatal(err)
	}
}

// unreleased admits, and cannot give the admission up.
type unreleased struct{}

type stuck struct{}

func (stuck) Release() error { return errDisk }

func (unreleased) Acquire(context.Context, fence.AcquireCommand) (*fence.AcquireResult, error) {
	return &fence.AcquireResult{Lock: stuck{}}, nil
}

func TestAnAdmissionThatIsNotGivenUpLeavesTheOutcomeUnknown(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := connect(Members{Lifetime: p.lifetime, Fence: unreleased{}})
	expect(t, c.join(t, a), "ok")
	expect(t, c.write(t), "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
}

func TestACoreWithoutALaunchRootAdmitsNoMember(t *testing.T) {
	c := connect(Admit(nil, nil))
	expect(t, c.join(t, a), "unavailable COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
	expect(t, c.write(t), "refused COMPUTER_MCP_MEMBER_UNJOINED")
	c.end()
}

// While an update holds the authority no change and no command begins, and a
// refused one is over nothing: it was claimed nowhere. The rest is served.
func TestAnUpdateKeepsChangesAndCommandsOut(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	under, held := 0, false
	c := connect(Members{Lifetime: p.lifetime, Fence: p.fence, Work: func() (func(), bool) {
		if held {
			return nil, false
		}
		under++
		return func() { under-- }, true
	}})
	expect(t, c.write(t), "refused COMPUTER_MCP_MEMBER_UNJOINED")
	expect(t, c.join(t, a), "ok")
	done := c.hold(t)
	if under != 1 {
		t.Fatal("a change under way is counted", under)
	}
	expect(t, done(), "ok")
	expect(t, c.call(t, "computer.process.start", "operation-start", struct{}{}), "ok")
	if under != 0 {
		t.Fatal("still counted", under)
	}
	held, c.calls = true, 0
	expect(t, c.write(t), "refused AUTHORITY_CHANGE_IN_PROGRESS")
	expect(t, c.call(t, "computer.process.start", "operation-held", struct{}{}), "refused AUTHORITY_CHANGE_IN_PROGRESS")
	expect(t, c.call(t, "operation.log.append", "", struct{}{}), "ok")
	if c.calls != 0 {
		t.Fatal("a refused change reached its owner")
	}
	// Refused before the fence: no effect is under way.
	if err := p.raise(); err != nil {
		t.Fatal(err)
	}
	c.end()
}
