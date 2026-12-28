package handoff

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSightGivesOnlyReadsAndControlAddsTheChanges(t *testing.T) {
	seen, controlled := served(Rights{See: true}, nil), served(Rights{See: true, Control: true}, nil)
	if c := seen.connector(); !c.Sees() || c.Controls() {
		t.Fatal("sight", c.Sees(), c.Controls())
	}
	if c := controlled.connector(); !c.Sees() || !c.Controls() {
		t.Fatal("control", c.Sees(), c.Controls())
	}
	if seen.opens != 0 || controlled.opens != 0 || len(seen.slotted.kinds) != 0 {
		t.Fatal("composing a slot opened the lifetime or took a lease")
	}
	for name, without := range map[string]func(*capability.HandoffSlot){
		"read": func(s *capability.HandoffSlot) { s.Read = nil }, "write": func(s *capability.HandoffSlot) { s.Write = nil },
		"publication": func(s *capability.HandoffSlot) { s.Published = nil }, "stop": func(s *capability.HandoffSlot) { s.Stopped = nil },
	} {
		slot := controlled.slotted.slot()
		without(&slot)
		if controlled.Over(slot).Sees() {
			t.Fatal("served without", name)
		}
	}
}

func TestEveryReadReachesItsOperation(t *testing.T) {
	s := served(Rights{See: true}, nil)
	c, ctx := s.connector(), context.Background()
	if out, err := c.Catalogue(ctx, CatalogueQuery{}); out == nil || err != nil {
		t.Fatal(out, err)
	}
	if out, err := c.List(ctx, ListQuery{Limit: 5, Cursor: "after"}); out == nil || err != nil || s.scripted.message != "list 5 after" {
		t.Fatal(out, err, s.scripted.message)
	}
	for _, asked := range []bool{true, false} {
		if out, err := c.Status(ctx, StatusQuery{TaskID: named, IncludeEvidence: asked}); out == nil || err != nil || s.scripted.message != "status "+named || s.scripted.evidence != asked {
			t.Fatal(out, err, s.scripted.message, s.scripted.evidence)
		}
	}
	if out, err := c.Result(ctx, ResultQuery{TaskID: named, DispatchID: "dispatch"}); out == nil || err != nil || s.scripted.message != "result "+named+" dispatch" {
		t.Fatal(out, err, s.scripted.message)
	}
	if out, err := c.Operation(ctx, OperationQuery{OperationID: "operation"}); out == nil || err != nil || s.scripted.message != "operation operation" {
		t.Fatal(out, err, s.scripted.message)
	}
	if s.opens != 1 || s.scripted.called != 6 {
		t.Fatal("the lifetime opened", s.opens, s.scripted.called)
	}
}

func TestEveryChangeReachesItsOperation(t *testing.T) {
	for name, told := range map[string]string{
		"create":   "create operation project " + head + " do the work",
		"message":  "message operation " + named + " dispatch go on",
		"continue": "continue operation " + named + " dispatch go on",
		"stop":     "stop operation " + named + " dispatch",
	} {
		s := served(Rights{See: true, Control: true}, nil)
		if _, err := changes[name](context.Background(), s.connector()); err != nil || s.scripted.message != told {
			t.Fatal(name, err, s.scripted.message)
		}
	}
}

func TestAChangeOutOfTimeReachesNothing(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	for name, millis := range map[string]string{"passed": "1", "too far": "99999999999999", "nothing": ""} {
		if out, err := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: millis}); out != nil || !errors.Is(err, task.ErrInvalid) {
			t.Fatal(name, out, err)
		}
	}
	// One whose call had ended is not a request that does not read.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := changes["create"](ended, s.connector()); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.opens != 0 || s.scripted.called != 0 || len(s.slotted.kinds) != 0 || s.grants.asked != 0 {
		t.Fatal("something ran", s.opens, s.scripted.called, s.slotted.kinds)
	}
}

func TestACallNeedsItsLeaseAndItsPublication(t *testing.T) {
	for name, withdraw := range map[string]func(*slotted){
		"lease refused": func(c *slotted) { c.refused.Store(true) },
		"lease ended":   func(c *slotted) { c.expired.Store(true) },
		"withdrawn":     func(c *slotted) { c.withdrawn.Store(true) },
		"stopped":       func(c *slotted) { c.stopped.Store(true) },
	} {
		s := served(Rights{See: true, Control: true}, nil)
		withdraw(s.slotted)
		if read, change := s.catalogue(), s.create(); read != task.ErrUnavailable || change != task.ErrUnavailable {
			t.Fatal(name, read, change)
		}
		if s.opens != 0 || s.scripted.called != 0 {
			t.Fatal(name, "reached the lifetime", s.opens, s.scripted.called)
		}
	}
}

// Reading the grant may make the scratch folder, so a change asks first whether
// its publication still names a task.
func TestAChangeAsksThePublicationBeforeItReadsTheGrant(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	s.slotted.withdrawn.Store(true)
	if err := s.create(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if s.grants.asked != 0 || len(s.slotted.kinds) != 0 || s.opens != 0 {
		t.Fatal("a withdrawn publication was followed by", s.grants.asked, s.slotted.kinds, s.opens)
	}
}

func TestWithdrawalDuringACallWithholdsTheAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err, want error
		effect    bool
	}{
		"a read":              {nil, task.ErrUnavailable, false},
		"a refused read":      {task.ErrNotFound, task.ErrUnavailable, false},
		"a read gone unknown": {task.ErrUnknown, task.ErrUnknown, false},
		"a stored create":     {nil, task.ErrUnknown, true},
		"an unknown create":   {task.ErrUnknown, task.ErrUnknown, true},
		// A repeat of a stored create can be answered with a refusal.
		"a refused create":       {task.ErrIdentity, task.ErrUnknown, true},
		"a create held by other": {capability.ErrHandoffHeld, capability.ErrHandoffHeld, true},
	} {
		for how, withdraw := range map[string]func(*slotted){
			"lease": func(s *slotted) { s.expired.Store(true) }, "publication": func(s *slotted) { s.withdrawn.Store(true) },
		} {
			s := served(Rights{See: true, Control: true}, nil)
			s.scripted.err = c.err
			s.scripted.during = func(caller capability.HandoffCaller) {
				if err := caller(context.Background()); err != nil {
					t.Fatal(name, how, "refused before the change", err)
				}
				withdraw(s.slotted)
				if err := caller(context.Background()); err != task.ErrUnavailable {
					t.Fatal(name, how, "the service was not told", err)
				}
			}
			var out any
			var err error
			if c.effect {
				made, failed := s.connector().Create(context.Background(), CreateCommand{OperationID: "operation", DeadlineMillis: deadline()})
				out, err = made == nil, failed
			} else {
				found, failed := s.connector().Catalogue(context.Background(), CatalogueQuery{})
				out, err = found == nil, failed
			}
			if err != c.want || out != true {
				t.Fatal(name, how, err)
			}
		}
	}
}

func TestAChangeTakesAWriteLeaseUnlessTheRouteOnlyReads(t *testing.T) {
	for name, c := range map[string]struct {
		grants granting
		kind   string
	}{
		"writes":    {granting{sandbox: "workspace-write"}, "write"},
		"reads":     {granting{sandbox: "read-only"}, "read"},
		"not known": {granting{err: errors.New("unread")}, "write"},
	} {
		s := served(Rights{See: true, Control: true}, nil)
		*s.grants = c.grants
		if change, read := s.create(), s.catalogue(); change != nil || read != nil || !slices.Equal(s.slotted.kinds, []string{c.kind, "read"}) {
			t.Fatal(name, change, read, s.slotted.kinds)
		}
	}
}

// asking is a lifetime whose create, message and status wait for a Codex that does
// not answer.
type asking struct {
	*scripted
	began chan struct{}
}

func (a asking) For(caller capability.HandoffCaller) calls {
	return waitingCall{a.scripted.For(caller), a.began}
}

type waitingCall struct {
	calls
	began chan struct{}
}

func (a waitingCall) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	if ctx.Err() != nil {
		return nil, task.ErrUnavailable // Nothing could be settled any more.
	}
	return &CreateResult{TaskID: named, Accepted: true, Receipt: task.Receipt{State: task.Uncertain}}, nil
}

// Message is one whose intent was not stored yet.
func (a waitingCall) Message(ctx context.Context, _ MessageCommand) (*MessageResult, error) {
	execution, cancel := deadlines().Execution(ctx)
	defer cancel()
	close(a.began)
	<-execution.Done()
	return nil, task.ErrUnavailable
}

func (a waitingCall) Status(ctx context.Context, _ StatusQuery) (*StatusResult, error) {
	close(a.began)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

// An owner's Stop ends the wait for Codex. What is stored is still told, and a
// read is over.
func TestAStopEndsTheWaitForCodex(t *testing.T) {
	for name, c := range map[string]struct {
		call func(context.Context, *Connector) (any, error)
		want error
	}{
		"create":  {changes["create"], nil},
		"message": {changes["message"], task.ErrUnavailable},
		"status": {func(ctx context.Context, c *Connector) (any, error) {
			return c.Status(ctx, StatusQuery{TaskID: named})
		}, task.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			s := served(Rights{See: true, Control: true}, nil)
			waiting := asking{s.scripted, make(chan struct{})}
			s.tasks = func() (tasks, error) { return waiting.For, nil }
			over, answered := make(chan struct{}), make(chan error, 1)
			go func() {
				out, err := c.call(budget.Ending(context.Background(), over), s.connector())
				if made, ok := out.(*CreateResult); err == nil && (!ok || made.Receipt.State != task.Uncertain) {
					err = errors.New("another answer")
				}
				answered <- err
			}()
			<-waiting.began
			s.slotted.stopped.Store(true)
			close(over)
			select {
			case err := <-answered:
				if err != c.want {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the call outlived the Stop")
			}
		})
	}
}
