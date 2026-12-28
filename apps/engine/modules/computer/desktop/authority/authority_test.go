package authority

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// free is a connector whose slot is free and a journal with nothing pending.
type free struct {
	capability.ExecutionConnector
	capability.OriginalStops
	capability.Admissions
}

func (free) Claim() (func(), bool)                              { return func() {}, true }
func (free) Running() bool                                      { return false }
func (free) Starting() bool                                     { return false }
func (free) Closed() bool                                       { return false }
func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

// counted is the owner of the desktop's facts as this route asks it.
type counted struct {
	capability.ResumeDesktop
	owner *host.Service
}

func (c counted) Facts() capability.ResumeFacts {
	held, err := c.owner.Facts(context.Background(), host.FactsQuery{})
	if err != nil {
		return capability.ResumeFacts{Closed: true}
	}
	return capability.ResumeFacts{Closed: held.Closed, Agent: held.Agent, Editing: held.Editing, Task: held.Task}
}

func (c counted) QuietForUpdate() (func(), bool) {
	held, err := c.owner.Quiet(context.Background(), host.QuietCommand{Update: true})
	if err != nil || held.Release == nil {
		return nil, false
	}
	return held.Release, true
}

// updating is the route over the real owners of the reservation, of the
// connector's slot and of the desktop's counts.
type updating struct {
	t         *testing.T
	calls     Calls
	authority *service.Service
	slot      *admission.Slot
	host      *host.Service
	pushes    uint64
}

func newUpdating(t *testing.T) *updating {
	t.Helper()
	u := &updating{t: t, slot: new(admission.Slot), host: host.New(host.Dependencies{}),
		authority: service.New(service.Dependencies{Connector: free{}, Stops: free{}, Desktop: free{}})}
	u.calls = (&route{}).calls()
	named := 0
	u.calls.Authority, u.calls.Slot, u.calls.Desktop = u.authority, u.slot, counted{owner: u.host}
	u.calls.NewID = func() string { named++; return "hold-" + strconv.Itoa(named) }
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
	asked, err := u.authority.Taken(context.Background(), service.TakenQuery{})
	if err != nil {
		u.t.Fatal(err)
	}
	return asked.Taken
}

// hold asks for the update's hold on the connection of ctx.
func (u *updating) hold(ctx context.Context) (held wire.ComputerAuthorityHeld) {
	u.t.Helper()
	got, err := u.calls.Methods()["computer.authority.hold"].Handle(ctx, envelope.Request{OperationID: "op", Body: json.RawMessage(`{"kind":"update"}`)})
	if err != nil || got.Status != "ok" || json.Unmarshal(got.Data, &held) != nil {
		u.t.Fatal(got, err)
	}
	return held
}

func (u *updating) release(id string) {
	u.t.Helper()
	ask[wire.ComputerAuthorityReleased](u.t, u.calls, "computer.authority.release", `{"id":"`+id+`"}`)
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
		if held.Status != "refused" || text(held.Code) != "UPDATE_WORK_PENDING" || held.Id != nil || held.HeldBy != nil || u.taken() {
			t.Fatalf("over %s: %s %s", name, held.Status, text(held.Code))
		}
		// The work goes on and ends as it would have without the question.
		if u.drained() {
			t.Fatal("the refused hold ended", name)
		}
		end()
		if !u.drained() {
			t.Fatal("still counted:", name)
		}
		if held = u.hold(context.Background()); held.Status != "done" || held.Id == nil || !u.taken() {
			t.Fatalf("after %s: %s %s", name, held.Status, text(held.Code))
		}
		u.release(*held.Id)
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
		if held := u.hold(context.Background()); held.Status != "done" || !u.slot.Busy() {
			t.Fatalf("over %s: %s %s", name, held.Status, text(held.Code))
		}
		free()
	}
}

// Over what has the reservation itself, a start of the connector or a change of
// the authority, the hold is refused too. The refusal names it, takes nothing and
// leaves nothing.
func TestTheUpdateHoldIsRefusedOverWhatHasTheReservation(t *testing.T) {
	for _, holder := range []service.Holder{service.ConnectorStart, service.AuthorityChange} {
		u := newUpdating(t)
		first, err := u.authority.Hold(context.Background(), service.HoldCommand{Holder: holder})
		if err != nil || first.Release == nil {
			t.Fatal(holder, err)
		}
		held := u.hold(context.Background())
		if held.Status != "refused" || text(held.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || text(held.HeldBy) != string(holder) || held.Id != nil {
			t.Fatalf("over %s: %s %s by %s", holder, held.Status, text(held.Code), text(held.HeldBy))
		}
		first.Release()
		if u.taken() {
			t.Fatal("a refused hold left the reservation taken")
		}
		if again := u.hold(context.Background()); again.Status != "done" {
			t.Fatal("after", holder, again.Status, text(again.Code))
		}
	}
}

// The hold keeps every task and edit out by itself, and so does the push that an
// update sends once it has the hold.
func TestTheUpdateHoldKeepsNewWorkOut(t *testing.T) {
	for _, kind := range []host.Kind{host.ChatTask, host.CodexTask, host.Edit} {
		u := newUpdating(t)
		held := u.hold(context.Background())
		if held.Status != "done" {
			t.Fatal(held.Status, text(held.Code))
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
		u.release(*held.Id)
		u.push(host.Snapshot{})
		if !u.drained() {
			t.Fatal("a refused entry is counted:", kind)
		}
		if got := u.enter(kind); got != host.Entered {
			t.Fatal("after the release:", kind, got)
		}
	}
}

// A second hold is refused at once and gives nothing to release, and a release
// of the first given twice frees no later one.
func TestTheUpdateHoldAskedForTwiceIsHeldOnce(t *testing.T) {
	u := newUpdating(t)
	first := u.hold(context.Background())
	second := u.hold(context.Background())
	if first.Status != "done" || second.Status != "refused" || text(second.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" ||
		text(second.HeldBy) != "authority-change" || second.Running != nil || second.Id != nil {
		t.Fatalf("%s, then %s %s by %s", first.Status, second.Status, text(second.Code), text(second.HeldBy))
	}
	u.release("hold-none")
	if !u.taken() {
		t.Fatal("an unknown name released the hold")
	}
	u.release(*first.Id)
	third := u.hold(context.Background())
	if third.Status != "done" || *third.Id == *first.Id {
		t.Fatal("after the release:", third.Status, text(third.Code))
	}
	u.release(*first.Id)
	if !u.taken() {
		t.Fatal("a second release of the first hold freed the later one")
	}
	u.release(*third.Id)
	if u.taken() {
		t.Fatal("still held")
	}
}

// The hold ends with the connection that took it. Until then no other
// connection gives it back.
func TestTheUpdateHoldEndsWithTheDesktopsConnection(t *testing.T) {
	u := newUpdating(t)
	connection, lose := context.WithCancel(context.Background())
	defer lose()
	held := u.hold(connection)
	if held.Status != "done" {
		t.Fatal(held.Status, text(held.Code))
	}
	u.release(*held.Id)
	if !u.taken() {
		t.Fatal("another connection released the hold")
	}
	lose()
	for deadline := time.Now().Add(10 * time.Second); u.taken(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the hold outlived its connection")
		}
	}
	if next := u.hold(context.Background()); next.Status != "done" {
		t.Fatal("after the connection:", next.Status, text(next.Code))
	}
}
