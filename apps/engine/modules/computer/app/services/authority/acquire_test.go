package authority

import (
	"context"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

func acquire(t *testing.T, s *Service, connection context.Context, update bool) *AcquireResult {
	t.Helper()
	// The request ends before its hold does.
	request, end := context.WithCancel(context.Background())
	defer end()
	result, err := s.Acquire(request, AcquireCommand{Update: update, Connection: connection})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func giveBack(t *testing.T, s *Service, connection context.Context, id string) {
	t.Helper()
	if _, err := s.Release(context.Background(), ReleaseCommand{ID: id, Connection: connection}); err != nil {
		t.Fatal(err)
	}
}

func TestEachKindHoldsItsOwn(t *testing.T) {
	s, w := open(t)
	slot, ctx := s.deps.Slot.(*admission.Slot), context.Background()
	update := acquire(t, s, ctx, true)
	if update.Status != Done || update.Code != "" || update.ID == "" || !s.taken() || slot.Busy() {
		t.Fatalf("%+v", update)
	}
	giveBack(t, s, ctx, update.ID)
	check := acquire(t, s, ctx, false)
	if check.Status != Done || check.ID == "" || s.taken() || !slot.Busy() {
		t.Fatalf("%+v", check)
	}
	giveBack(t, s, ctx, check.ID)
	if slot.Busy() || s.taken() {
		t.Fatal("held after its release")
	}
	// The reservation is a change's, which the refusal names.
	w.on["apply"] = func() {
		if got := acquire(t, s, ctx, true); got.Status != Refused || got.Code != codeTransition || got.ID != "" ||
			got.HeldBy != AuthorityChange || got.Running != "computer.rename" || w.quiets != 0 {
			t.Errorf("%+v", got)
		}
	}
	change(t, s, w, rename)
	if w.on["apply"] != nil {
		t.Fatal("asked beside no change")
	}
	// The slot is another's, which no check waits for.
	free, _ := slot.Claim()
	if got := acquire(t, s, ctx, false); got.Status != Refused || got.Code != "CONNECTOR_ALREADY_RUNNING" || got.ID != "" {
		t.Fatalf("%+v", got)
	}
	free()
	// Once closed only the update that closed it still holds.
	w.closed = true
	if got := acquire(t, s, ctx, false); got.Status != Refused || got.Code != codeTransition || slot.Busy() {
		t.Fatalf("%+v", got)
	}
	if got := acquire(t, s, ctx, true); got.Status != Done {
		t.Fatalf("%+v", got)
	}
}

// Only a granted hold of an update tells of the tasks handed off.
func TestOnlyAHeldUpdateIsToldOfTheTasksHandedOff(t *testing.T) {
	s, _ := open(t)
	ctx, asked := context.Background(), 0
	s.deps.HandedOff = func() string {
		if asked++; !s.taken() {
			t.Error("asked without the hold")
		}
		return "some"
	}
	if got := acquire(t, s, ctx, false); got.Status != Done || got.HandedOff != "" || asked != 0 {
		t.Fatalf("%+v", got)
	}
	held := acquire(t, s, ctx, true)
	if held.Status != Done || held.HandedOff != "some" {
		t.Fatalf("%+v", held)
	}
	if got := acquire(t, s, ctx, true); got.Status != Refused || got.HandedOff != "" || asked != 1 {
		t.Fatalf("%+v", got)
	}
}

// An update waits for what the desktop has under way before it takes anything,
// and keeps new work off for as long as it is held.
func TestAnUpdateIsHeldOverNothingUnderWay(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	w.working = true
	if got := acquire(t, s, ctx, true); got.Status != Refused || got.Code != "UPDATE_WORK_PENDING" || got.ID != "" || got.HeldBy != "" || s.taken() {
		t.Fatalf("%+v", got)
	}
	// A check asks for no quiet and takes none.
	check := acquire(t, s, ctx, false)
	if check.Status != Done || w.quiets != 0 {
		t.Fatal(check.Status, w.quiets)
	}
	giveBack(t, s, ctx, check.ID)
	w.working = false
	held := acquire(t, s, ctx, true)
	if held.Status != Done || w.quiets != 1 {
		t.Fatal(held.Status, w.quiets)
	}
	// The reservation is another's: the work this one kept off goes on.
	if got := acquire(t, s, ctx, true); got.Status != Refused || got.Code != codeTransition || w.quiets != 1 {
		t.Fatal(got.Status, got.Code, w.quiets)
	}
	giveBack(t, s, ctx, held.ID)
	if w.quiets != 0 || s.taken() {
		t.Fatal(w.quiets, s.taken())
	}
}

// An update that the owner asks for ends no command. A desktop that closed before
// it asked, at Quit or to restore the earlier version, ends them with its stop.
func TestAnUpdateIsHeldOverNoRunningCommand(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	w.executing = true
	if got := acquire(t, s, ctx, true); got.Status != Refused || got.Code != "UPDATE_WORK_PENDING" || got.ID != "" || w.quiets != 0 || s.taken() {
		t.Fatalf("%+v %d", got, w.quiets)
	}
	// A new command is kept out before the running ones are counted.
	s.deps.Executing = func() bool {
		if w.quiets != 1 || s.taken() {
			t.Error("counted while a command could still begin")
		}
		return false
	}
	for _, w.closed = range []bool{false, true} {
		if w.closed {
			s.deps.Executing = func() bool { return true }
		}
		got := acquire(t, s, ctx, true)
		if got.Status != Done || w.quiets != 1 {
			t.Fatal(w.closed, got.Status, got.Code, w.quiets)
		}
		giveBack(t, s, ctx, got.ID)
	}
}

// counted is the owner of the desktop's facts as this route asks it.
type counted struct {
	owner *host.Service
}

func (c counted) Facts() capability.ResumeFacts {
	held, err := c.owner.Facts(context.Background(), host.FactsQuery{})
	if err != nil {
		return capability.ResumeFacts{Closed: true}
	}
	return capability.ResumeFacts{Closed: held.Closed, Agent: held.Agent, Editing: held.Editing, Task: held.Task}
}

func (c counted) Closed() bool      { return c.Facts().Closed }
func (c counted) AgentActive() bool { return c.Facts().Agent }

func (c counted) QuietForUpdate() (func(), bool) {
	held, err := c.owner.Quiet(context.Background(), host.QuietCommand{Update: true})
	if err != nil || held.Release == nil {
		return nil, false
	}
	return held.Release, true
}

// updating is the service over the real owners of the connector's slot and of the
// desktop's counts.
type updating struct {
	t         *testing.T
	authority *Service
	slot      *admission.Slot
	host      *host.Service
	pushes    uint64
}

func newUpdating(t *testing.T) *updating {
	t.Helper()
	u := &updating{t: t, slot: new(admission.Slot), host: host.New(host.Dependencies{})}
	named := 0
	u.authority = New(Dependencies{Connector: free{}, Stops: free{}, Desktop: counted{u.host}, Slot: u.slot,
		Executing: func() bool { return false }, NewID: func() string { named++; return "hold-" + strconv.Itoa(named) }, AfterFunc: context.AfterFunc})
	u.push(host.Snapshot{})
	return u
}

func (u *updating) push(snapshot host.Snapshot) {
	u.t.Helper()
	u.pushes++
	if _, err := u.host.Push(context.Background(), host.PushCommand{Counter: u.pushes, Snapshot: snapshot}); err != nil {
		u.t.Fatal(err)
	}
}

func (u *updating) enter(kind host.Kind) host.Admission {
	u.t.Helper()
	entered, err := u.host.Enter(context.Background(), host.EnterCommand{Operation: "work", Kind: kind})
	if err != nil {
		u.t.Fatal(err)
	}
	return entered.Admission
}

func (u *updating) leave() {
	u.t.Helper()
	if _, err := u.host.Leave(context.Background(), host.LeaveCommand{Operation: "work"}); err != nil {
		u.t.Fatal(err)
	}
}

// drained reports whether the counts let a drain of the connector begin.
func (u *updating) drained() bool {
	u.t.Helper()
	quiet, err := u.host.Quiet(context.Background(), host.QuietCommand{})
	if err != nil {
		u.t.Fatal(err)
	}
	if quiet.Release == nil {
		return false
	}
	quiet.Release()
	return true
}

func (u *updating) taken() bool {
	u.t.Helper()
	asked, err := u.authority.Taken(context.Background(), TakenQuery{})
	if err != nil {
		u.t.Fatal(err)
	}
	return asked.Taken
}

// hold asks for the update's hold on that connection.
func (u *updating) hold(connection context.Context) *AcquireResult {
	u.t.Helper()
	return acquire(u.t, u.authority, connection, true)
}

func (u *updating) release(id string) {
	u.t.Helper()
	giveBack(u.t, u.authority, context.Background(), id)
}

// The hold asks for the counts that a drain asks for: over any of them it is
// refused, takes nothing and leaves the work alone. Once that ended it is granted.
func TestTheUpdateHoldIsRefusedOverTheWorkThatIsCounted(t *testing.T) {
	enters := func(kind host.Kind) func(*updating) func() {
		return func(u *updating) func() {
			if got := u.enter(kind); got != host.Entered {
				u.t.Fatal(kind, got)
			}
			return u.leave
		}
	}
	for name, begin := range map[string]func(*updating) func(){
		"a ChatGPT task":    enters(host.ChatTask),
		"a Codex host task": enters(host.CodexTask),
		"an edit":           enters(host.Edit),
		"a settings request": func(u *updating) func() {
			u.push(host.Snapshot{Configuring: true})
			return func() { u.push(host.Snapshot{}) }
		},
	} {
		u := newUpdating(t)
		end := begin(u)
		if u.drained() {
			t.Fatal("not counted:", name)
		}
		held := u.hold(context.Background())
		if held.Status != Refused || held.Code != "UPDATE_WORK_PENDING" || held.ID != "" || held.HeldBy != "" || u.taken() {
			t.Fatalf("over %v: %v %v", name, held.Status, held.Code)
		}
		// The work goes on and ends as it would have without the question.
		if u.drained() {
			t.Fatal("the refused hold ended", name)
		}
		end()
		if !u.drained() {
			t.Fatal("still counted:", name)
		}
		if held = u.hold(context.Background()); held.Status != Done || held.ID == "" || !u.taken() {
			t.Fatalf("after %v: %v %v", name, held.Status, held.Code)
		}
		u.release(held.ID)
		if u.taken() {
			t.Fatal("still held after", name)
		}
	}
}

// The connector's one task is not asked for either: a check that lasts between
// its calls, or a claim of the slot alone. The desktop refuses over it
// (updateBlocker, UPDATE_CONNECTOR_ACTIVE).
func TestTheUpdateHoldIsGrantedOverTheConnectorsTask(t *testing.T) {
	for name, begin := range map[string]func(*admission.Slot) (func(), bool){
		"a check": func(s *admission.Slot) (func(), bool) { return s.Hold(func() {}) },
		"a claim": func(s *admission.Slot) (func(), bool) { return s.Claim() },
	} {
		u := newUpdating(t)
		free, claimed := begin(u.slot)
		if !claimed {
			t.Fatal(name)
		}
		if held := u.hold(context.Background()); held.Status != Done || !u.slot.Busy() {
			t.Fatalf("over %v: %v %v", name, held.Status, held.Code)
		}
		free()
	}
}

// Over what has the reservation itself, a start of the connector or a change of
// the authority, the hold is refused too. The refusal names it, takes nothing and
// leaves nothing.
func TestTheUpdateHoldIsRefusedOverWhatHasTheReservation(t *testing.T) {
	for _, holder := range []Holder{ConnectorStart, AuthorityChange} {
		u := newUpdating(t)
		first, err := u.authority.Hold(context.Background(), HoldCommand{Holder: holder})
		if err != nil || first.Release == nil {
			t.Fatal(holder, err)
		}
		held := u.hold(context.Background())
		if held.Status != Refused || held.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || held.HeldBy != holder || held.ID != "" {
			t.Fatalf("over %v: %v %v by %v", holder, held.Status, held.Code, held.HeldBy)
		}
		first.Release()
		if u.taken() {
			t.Fatal("a refused hold left the reservation taken")
		}
		if again := u.hold(context.Background()); again.Status != Done {
			t.Fatal("after", holder, again.Status, again.Code)
		}
	}
}

// The hold keeps every task and edit out by itself, and so does the push that an
// update sends once it has the hold.
func TestTheUpdateHoldKeepsNewWorkOut(t *testing.T) {
	for _, kind := range []host.Kind{host.ChatTask, host.CodexTask, host.Edit} {
		u := newUpdating(t)
		held := u.hold(context.Background())
		if held.Status != Done {
			t.Fatal(held.Status, held.Code)
		}
		if got := u.enter(kind); got != host.Busy {
			t.Fatal("under the hold alone:", kind, got)
		}

		u.push(host.Snapshot{Update: true})
		if got := u.enter(kind); got != host.Closed {
			t.Fatal("under the hold of a closed desktop:", kind, got)
		}
		// The refused one is not counted: the update that is called off opens
		// admission over nothing under way.
		u.release(held.ID)
		u.push(host.Snapshot{})
		if !u.drained() {
			t.Fatal("a refused entry is counted:", kind)
		}
		if got := u.enter(kind); got != host.Entered {
			t.Fatal("after the release:", kind, got)
		}
	}
}
