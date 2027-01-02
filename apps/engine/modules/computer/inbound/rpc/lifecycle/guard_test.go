//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/pkg/envelope"
)

// Which rule holds for a call goes by its name, and by whether it settles.
func TestTheClassesOfTheCalls(t *testing.T) {
	for class, names := range map[lifecyclesvc.Class][]string{
		lifecyclesvc.Recording: {"operation.log.append", "operation.log.labels", "operation.log.flush"},
		lifecyclesvc.Searching: {"computer.workspace.search"},
		lifecyclesvc.Class(0):  {"computer.workspace.edit", "computer.workspace.write", "computer.workspace.remove", "computer.process.start", "operation.log.lookup", "computer.workspace.read", "computer.process.cancel", "task.handoff.create"},
	} {
		for _, name := range names {
			settling := lifecyclesvc.Settling
			if class == lifecyclesvc.Recording || class == lifecyclesvc.Searching {
				settling = class
			}
			if got := classOf(name, envelope.Method{}); got != class {
				t.Error(name, got)
			}
			if got := classOf(name, envelope.Method{Settles: true}); got != settling {
				t.Error(name, "settling", got)
			}
		}
	}
}

// The interceptor changes the handler alone, and leaves the shared set as it is.
// What a call answers passes as it is, an error too.
func TestTheRestOfAMethodStays(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	shared := map[string]envelope.Method{
		"computer.workspace.read": {
			Shared: true,
			Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return nil, errDisk
			},
		},
		"computer.workspace.search": {
			Concurrent: true,
			Lane: envelope.Lane{
				Name: "lane",
				Body: "Empty",
			},
			Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return &envelope.Outcome{
					Status:        "refused",
					Code:          "CODE",
					RefusalReason: "reason",
				}, nil
			},
		},
	}
	c := &connection{}
	c.methods, c.end = p.owners().Session(t, shared)
	defer c.end()
	if len(shared) != 2 || len(c.methods) != 5 || !c.methods["computer.workspace.read"].Shared ||
		!c.methods["computer.workspace.search"].Concurrent || c.methods["computer.workspace.search"].Lane.Name != "lane" {
		t.Fatal(shared, c.methods)
	}
	expect(t, c.join(t, a), "ok")
	if out, err := c.methods["computer.workspace.read"].Handle(ctx, envelope.Request{}); out != nil || !errors.Is(err, errDisk) {
		t.Fatal(out, err)
	}
	if out, err := c.methods["computer.workspace.search"].Handle(ctx, envelope.Request{}); err != nil || out.Code != "CODE" || out.RefusalReason != "reason" {
		t.Fatal(out, err)
	}
}

func TestAConnectionWithoutAServerServesNothing(t *testing.T) {
	methods, end := Sessions(func() (Membership, Bind) {
		member := lifecyclesvc.New(lifecyclesvc.Deps{Gate: &sync.Mutex{}})
		return member, func(run func(context.Context, lifecyclesvc.Under)) lifecyclesvc.Serving {
			return lifecyclesvc.For(member, run)
		}
	},
		func(*Server) (map[string]envelope.Method, error) { return nil, errDisk })(map[string]envelope.Method{"computer.workspace.read": {}})
	end()
	if len(methods) != 0 {
		t.Fatal(methods)
	}
}

// A raise waits for no effect: it is refused while one runs, and an effect
// during a phase is refused with the code the tool always answered.
func TestEveryToolCallRunsInsideTheFence(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := p.connect(t)
	expect(t, c.join(t, a), "ok")
	done := c.hold(t)
	if err := p.raise(); !errors.Is(err, domain.ErrFenceBusy) {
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
	c.methods, c.end = p.owners().Session(t, shared)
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
	if err := p.fence.Lower(ctx, "summary"); err != nil {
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
	c := p.connect(t)
	expect(t, c.join(t, a), "ok")
	done := c.hold(t)
	p.stop(t)
	out, err := c.methods["computer.member.observe"].Handle(ctx, envelope.Request{
		RequestID: "request",
		Body:      []byte("{}"),
	})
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
	c.methods, c.end = p.owners().Session(t, map[string]envelope.Method{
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

// held starts a search that runs until its context ends, over a joined member
// of these owners, and returns once it is under way.
func held(t *testing.T, from owners) (*connection, <-chan string) {
	t.Helper()
	entered := make(chan struct{})
	c := &connection{}
	c.methods, c.end = from.Session(t, map[string]envelope.Method{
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

func finished(t *testing.T, answered <-chan string, want string) {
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
	c, answered := held(t, p.owners())
	p.stop(t)
	finished(t, answered, "refused COMPUTER_MCP_STOPPING")
	expect(t, c.leave(t, false), "ok")
	if err := p.confirm(); err != nil {
		t.Fatal(err)
	}
}

// A call that settles is told of a Stop and ends by itself, its context intact. A
// change says what became of it; what a read found is not given out.
func TestAStopIsToldToACallThatSettles(t *testing.T) {
	for operation, want := range map[string]string{
		"operation": "refused TASK_NOT_SENT",
		"":          "unknown COMPUTER_MCP_STOPPING",
	} {
		p := compose(t)
		p.prepare(t, a)
		c, entered := &connection{}, make(chan struct{})
		c.methods, c.end = p.owners().Session(t, map[string]envelope.Method{
			"task.handoff.create": {
				Settles: true,
				Handle: func(call context.Context, r envelope.Request) (*envelope.Outcome, error) {
					close(entered)
					<-r.Ending
					if call.Err() != nil {
						t.Error("the call was cut")
					}
					return &envelope.Outcome{
						Status: "refused",
						Code:   "TASK_NOT_SENT",
					}, nil
				},
			},
		})
		expect(t, c.join(t, a), "ok")
		answered := make(chan string, 1)
		go func() { answered <- c.call(t, "task.handoff.create", operation, struct{}{}) }()
		<-entered
		p.stop(t)
		finished(t, answered, want)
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
	c, answered := held(t, p.owners())
	markerRepo, err := lifecyclerepo.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	other, err := lifecyclecap.New(markerRepo, p.fence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.BeginStop(ctx); err != nil {
		t.Fatal(err)
	}
	finished(t, answered, "refused COMPUTER_MCP_STOPPING")
	expect(t, c.leave(t, false), "ok")
}

// The refusal of a stopped search does not hide that the fence was not given up.
func TestAStoppedSearchStillSaysThatTheFenceWasNotGivenUp(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	_, answered := held(t, owners{
		lifetime: p.lifetime,
		fence:    unreleased{},
	})
	p.stop(t)
	finished(t, answered, "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
}

// unread is a root whose Stop marker cannot be read once a member joined.
type unread struct {
	*lifecyclerepo.Repo
	lost *bool
}

func (u unread) HasMarker(name string) (bool, error) {
	if *u.lost {
		return false, errDisk
	}
	return u.Repo.HasMarker(name)
}

func TestAMarkerThatCannotBeReadCountsAsAStop(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	markerRepo, err := lifecyclerepo.New(p.root)
	if err != nil {
		t.Fatal(err)
	}
	lost := false
	lifetime, err := lifecyclecap.New(unread{markerRepo, &lost}, p.fence)
	if err != nil {
		t.Fatal(err)
	}
	c := over(t, owners{
		lifetime: lifetime,
		fence:    p.fence,
	})
	expect(t, c.join(t, a), "ok")
	lost = true
	expect(t, c.write(t), "refused COMPUTER_MCP_STOPPING")
	if c.calls != 0 {
		t.Fatal("the call reached its owner")
	}
	expect(t, c.call(t, "computer.member.observe", "", struct{}{}), "refused COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
}

// waited admits only once it is let, so that something happens meanwhile.
type waited struct {
	*fencecap.Capability
	asked chan struct{}
	let   chan struct{}
}

func (w waited) Admit(c context.Context, giveWay func(error)) (repoport.FenceLock, error) {
	close(w.asked)
	<-w.let
	return w.Capability.Admit(c, giveWay)
}

func TestAStopDuringTheWaitForTheFenceDispatchesNothing(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	admission := waited{p.fence, make(chan struct{}), make(chan struct{})}
	c := over(t, owners{
		lifetime: p.lifetime,
		fence:    admission,
	})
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
	if err := p.raise(); err != nil {
		t.Fatal("the admission was kept", err)
	}
}

// unreleased admits, and cannot give the admission up.
type unreleased struct{}

type stuck struct{}

func (stuck) Release() error { return errDisk }

func (unreleased) Admit(context.Context, func(error)) (repoport.FenceLock, error) {
	return stuck{}, nil
}

func TestAnAdmissionThatIsNotGivenUpLeavesTheOutcomeUnknown(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	c := over(t, owners{
		lifetime: p.lifetime,
		fence:    unreleased{},
	})
	expect(t, c.join(t, a), "ok")
	expect(t, c.write(t), "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
}
