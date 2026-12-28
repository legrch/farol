package handoff

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const named = "t-0123456789abcdef01234567"

func deadline() string {
	return strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10)
}

type wall struct{}

func (wall) Now() time.Time { return time.Now() }

// scripted answers each operation with what the test put there, after during.
type scripted struct {
	during  func(capability.HandoffCaller)
	err     error
	called  int
	message string
	// evidence says whether the last status asked for it.
	evidence bool
}

func (s *scripted) ask(caller capability.HandoffCaller) error {
	s.called++
	if s.during != nil {
		s.during(caller)
	}
	return s.err
}

// scriptedCall is the scripted lifetime for one caller.
type scriptedCall struct {
	*scripted
	caller capability.HandoffCaller
}

func (s *scripted) For(caller capability.HandoffCaller) calls { return scriptedCall{s, caller} }

func (s scriptedCall) Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error) {
	return &CatalogueResult{}, s.ask(s.caller)
}
func (s scriptedCall) List(_ context.Context, q ListQuery) (*ListResult, error) {
	s.message = "list " + strconv.Itoa(q.Limit) + " " + q.Cursor
	return &ListResult{}, s.ask(s.caller)
}
func (s scriptedCall) Status(_ context.Context, q StatusQuery) (*StatusResult, error) {
	s.evidence, s.message = q.IncludeEvidence, "status "+q.TaskID
	return &StatusResult{}, s.ask(s.caller)
}
func (s scriptedCall) Result(_ context.Context, q ResultQuery) (*ResultResult, error) {
	s.message = "result " + q.TaskID + " " + q.DispatchID
	return &ResultResult{}, s.ask(s.caller)
}
func (s scriptedCall) Operation(_ context.Context, q OperationQuery) (*OperationResult, error) {
	s.message = "operation " + q.OperationID
	return &OperationResult{}, s.ask(s.caller)
}
func (s scriptedCall) Create(_ context.Context, c CreateCommand) (*CreateResult, error) {
	s.message = strings.Join([]string{"create", c.OperationID, c.ProjectID, c.ExpectedRevision, c.Message}, " ")
	return &CreateResult{TaskID: named, Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Message(_ context.Context, c MessageCommand) (*MessageResult, error) {
	s.message = strings.Join([]string{"message", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &MessageResult{Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Continue(_ context.Context, c ContinueCommand) (*ContinueResult, error) {
	s.message = strings.Join([]string{"continue", c.OperationID, c.TaskID, c.DispatchID, c.Message}, " ")
	return &ContinueResult{Accepted: true}, s.ask(s.caller)
}
func (s scriptedCall) Stop(_ context.Context, c StopCommand) (*StopResult, error) {
	s.message = strings.Join([]string{"stop", c.OperationID, c.TaskID, c.DispatchID}, " ")
	return &StopResult{Requested: true}, s.ask(s.caller)
}

type granting struct {
	sandbox string
	err     error
	asked   int
}

func (g *granting) Current(context.Context) (*capability.HandoffGrant, error) {
	g.asked++
	if g.err != nil {
		return nil, g.err
	}
	return &capability.HandoffGrant{Sandbox: g.sandbox}, nil
}

// slotted is one slot whose lease and publication a test withdraws.
type slotted struct {
	refused, withdrawn, expired, stopped atomic.Bool
	kinds                                []string
	// asked runs while the lease is asked whether it still stands.
	asked func()
}

func (s *slotted) lease(kind string) capability.HandoffLease {
	return func(context.Context) (time.Time, func(context.Context) error, error) {
		s.kinds = append(s.kinds, kind)
		if s.refused.Load() {
			return time.Time{}, nil, task.ErrState
		}
		return time.Now().Add(20 * time.Second), func(context.Context) error {
			if s.asked != nil {
				s.asked()
			}
			if s.expired.Load() {
				return task.ErrState
			}
			return nil
		}, nil
	}
}

func (s *slotted) slot() capability.HandoffSlot {
	return capability.HandoffSlot{Read: s.lease("read"), Write: s.lease("write"), Published: func(context.Context) error {
		if s.withdrawn.Load() {
			return task.ErrState
		}
		return nil
	}, Stopped: func(context.Context) func(context.Context) bool {
		return func(context.Context) bool { return s.stopped.Load() }
	}}
}

// serving is a run over scripted operations.
type serving struct {
	*Run
	scripted *scripted
	owner    *ownerScript
	grants   *granting
	slotted  *slotted
	opens    int
	opening  error
	retired  atomic.Int32
}

// unopened opens a lifetime without ports, over which nothing is served.
func unopened() (Dependencies, error) { return Dependencies{}, nil }

func parts() RunDependencies {
	return RunDependencies{Rights: Rights{See: true}, Grants: &granting{}, Open: unopened, Budget: deadlines(), Clock: wall{}, WithDeadline: context.WithDeadline,
		Retire: func(context.Context, func(context.Context) bool) error { return nil }}
}

func served(rights Rights, ways capability.HandoffOwners) *serving {
	s := &serving{scripted: &scripted{}, owner: &ownerScript{}, grants: &granting{sandbox: "workspace-write"}, slotted: &slotted{}}
	d := parts()
	d.Rights, d.Grants, d.Ways = rights, s.grants, ways
	d.Retire = func(ctx context.Context, join func(context.Context) bool) error {
		s.retired.Add(1)
		join(ctx)
		return nil
	}
	if s.Run = NewRun(d); s.Run == nil {
		return s
	}
	s.tasks = opened(func() (tasks, error) { s.opens++; return s.scripted.For, s.opening })
	if ways != nil {
		s.owned = opened(func() (ownedTasks, error) { s.opens++; return s.owner, s.opening })
	}
	return s
}

func (s *serving) connector() *Connector { return s.Over(s.slotted.slot()) }

func (s *serving) create() error {
	_, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	return err
}

func (s *serving) catalogue() error {
	_, err := s.connector().Catalogue(context.Background(), CatalogueQuery{})
	return err
}

// changes make each change of a task with what names it.
var changes = map[string]func(context.Context, *Connector) (any, error){
	"create": func(ctx context.Context, c *Connector) (any, error) {
		return c.Create(ctx, CreateCommand{OperationID: "operation", DeadlineMillis: deadline(), ProjectID: "project", ExpectedRevision: head, Message: "do the work"})
	},
	"message": func(ctx context.Context, c *Connector) (any, error) {
		return c.Message(ctx, MessageCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"continue": func(ctx context.Context, c *Connector) (any, error) {
		return c.Continue(ctx, ContinueCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch", Message: "go on"})
	},
	"stop": func(ctx context.Context, c *Connector) (any, error) {
		return c.Stop(ctx, StopCommand{OperationID: "operation", DeadlineMillis: deadline(), TaskID: named, DispatchID: "dispatch"})
	},
}

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "control alone": {Control: true}} {
		s := served(rights, nil)
		if s.Run != nil {
			t.Fatal(name, "composed")
		}
		if c := s.connector(); c.Sees() || c.Controls() || s.Owner() != nil || s.Serves() {
			t.Fatal(name, "served")
		}
		s.Settle(context.Background())
		if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 || s.opens != 0 {
			t.Fatal(name, "something ran", err)
		}
	}
	if NewRun(parts()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*RunDependencies){
		"grants": func(d *RunDependencies) { d.Grants = nil }, "opening": func(d *RunDependencies) { d.Open = nil },
		"budget": func(d *RunDependencies) { d.Budget = nil }, "retire": func(d *RunDependencies) { d.Retire = nil },
		"clock": func(d *RunDependencies) { d.Clock = nil }, "deadline": func(d *RunDependencies) { d.WithDeadline = nil },
	} {
		d := parts()
		without(&d)
		if NewRun(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

// The owner's own operations alone do not turn the handoff on.
func TestARunServesWhatTheLaunchTurnedOn(t *testing.T) {
	for _, rights := range []Rights{{}, {See: true}, {See: true, Control: true}} {
		if got := served(rights, &ownerWay{}).Serves(); got != rights.See {
			t.Fatal(rights, got)
		}
	}
}

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct{ err, want error }{
		"unproved": {task.ErrState, task.ErrUnknown}, "refused": {task.ErrUnavailable, task.ErrUnavailable}, "without ports": {nil, task.ErrUnavailable},
	} {
		opens, d := 0, parts()
		d.Open, d.Ways = func() (Dependencies, error) { opens++; return Dependencies{}, c.err }, &ownerWay{}
		run := NewRun(d)
		for range 2 {
			if out, err := run.Over((&slotted{}).slot()).List(context.Background(), ListQuery{}); out != nil || err != c.want {
				t.Fatal(name, out, err)
			}
			if out, err := run.Owner().List(context.Background()); out != nil || err != c.want {
				t.Fatal(name, "owner", out, err)
			}
		}
		if opens != 2 {
			t.Fatal(name, "opened", opens)
		}
	}
}

// A lifetime that is not there is refused as any other missing port is.
func TestAnOpeningWithoutItsLifetimeServesNothing(t *testing.T) {
	d, whole := parts(), start(t).d
	whole.Lifetime = nil
	d.Rights.Control, d.Open = true, func() (Dependencies, error) { return whole, nil }
	run := NewRun(d)
	for name, change := range changes {
		if _, err := change(context.Background(), run.Over((&slotted{}).slot())); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}

func TestEveryCallerIsAnsweredByTheOneOpening(t *testing.T) {
	opens, inside, resume := 0, make(chan struct{}), make(chan struct{})
	open := opened(func() (int, error) { opens++; close(inside); <-resume; return 7, task.ErrState })
	answered := make(chan error, 4)
	for range 4 {
		go func() {
			value, err := open()
			if value != 7 {
				err = errors.New("another answer")
			}
			answered <- err
		}()
	}
	<-inside
	close(resume)
	for range 4 {
		if err := <-answered; err != task.ErrState {
			t.Error(err)
		}
	}
	if opens != 1 {
		t.Fatal("opened", opens)
	}
}
