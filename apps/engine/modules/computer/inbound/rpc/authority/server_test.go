package authority

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// recorder answers every command and notes what it was asked.
type recorder struct {
	applied  []authoritycap.ApplyCommand
	acquired []authoritysvc.AcquireHoldCommand
	released []authoritysvc.ReleaseHoldCommand
	change   authoritycap.ApplyResult
	hold     authoritysvc.AcquireHoldResult
	fails    error
	// during runs while the owner has a command.
	during func()
	// reads counts the reads of the settings, each of which fails with lost.
	reads int
	lost  error
}

func (r *recorder) answered() error {
	if r.during != nil {
		r.during()
	}
	return r.fails
}

func (r *recorder) Apply(_ context.Context, command authoritycap.ApplyCommand) (*authoritycap.ApplyResult, error) {
	r.applied = append(r.applied, command)
	return &r.change, r.answered()
}

func (r *recorder) AcquireHold(_ context.Context, command authoritysvc.AcquireHoldCommand) (*authoritysvc.AcquireHoldResult, error) {
	r.acquired = append(r.acquired, command)
	return &r.hold, r.answered()
}

func (r *recorder) ReleaseHold(_ context.Context, command authoritysvc.ReleaseHoldCommand) error {
	r.released = append(r.released, command)
	return r.answered()
}

func (r *recorder) state(ctx context.Context) (*computerv1.SettingsState, error) {
	r.reads++
	return &computerv1.SettingsState{
		Sequence: "1",
		Served:   "none",
	}, errors.Join(r.lost, ctx.Err())
}

func (r *recorder) asked() int { return len(r.applied) + len(r.acquired) + len(r.released) }

// opened are the methods over owner, opened as boot does.
func opened(t *testing.T, changes Changes, holds reservations, state func(context.Context) (*computerv1.SettingsState, error)) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(changes, holds, state).Register(server)
	methods, err := rpc.Bind(server, invocation.Name, computerv1connect.AuthorityServiceChangeAuthorityProcedure,
		computerv1connect.AuthorityServiceHoldAuthorityProcedure, computerv1connect.AuthorityServiceReleaseAuthorityProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(methods, fence.New().Claim)
}

func served(t *testing.T, owner *recorder) map[string]envelope.Method {
	t.Helper()
	return opened(t, owner, owner, owner.state)
}

// answering is a recorder whose answers have the shapes of the wire.
func answering() *recorder {
	return &recorder{
		change: authoritycap.ApplyResult{Status: authoritycap.Done},
		hold: authoritysvc.AcquireHoldResult{
			Status: authoritycap.Refused,
			Code:   "AUTHORITY_CHANGE_IN_PROGRESS",
		},
	}
}

const (
	changeName, holdName, releaseName = "computer.authority.change", "computer.authority.hold", "computer.authority.release"

	shownState = `"state":{"sequence":"1","served":"none"}`
	renaming   = `{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","revision":"7","input":"{\"name\":\"a\"}"}}`
)

func bodies() map[string]string {
	return map[string]string{
		changeName:  renaming,
		holdName:    `{"kind":"check"}`,
		releaseName: `{"id":"hold"}`,
	}
}

func call(t *testing.T, connection context.Context, methods map[string]envelope.Method, name, operation, body string) *envelope.Outcome {
	t.Helper()
	out, err := methods[name].Handle(connection, envelope.Request{
		OperationID: operation,
		Body:        json.RawMessage(body),
	})
	if err != nil {
		t.Fatal(name, err)
	}
	return out
}

func answers(t *testing.T, out *envelope.Outcome, want string) {
	t.Helper()
	var got, wanted any
	if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || json.Unmarshal([]byte(want), &wanted) != nil {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
	one, _ := json.Marshal(got)
	two, _ := json.Marshal(wanted)
	if string(one) != string(two) {
		t.Fatalf("\n got %s\nwant %s", out.Data, want)
	}
}

func TestEveryMethodRunsBesideTheOthers(t *testing.T) {
	methods := served(t, answering())
	if len(methods) != len(bodies()) {
		t.Fatal(methods)
	}
	for name := range bodies() {
		if method := methods[name]; !method.Concurrent || method.Shared || method.Settles {
			t.Error(name, method)
		}
	}
}

func TestARepeatedOrFormlessRequestRunsNothing(t *testing.T) {
	r := answering()
	methods := served(t, r)
	for name, body := range bodies() {
		for _, row := range []struct {
			operation string
			body      string
			status    string
			code      string
		}{
			{name, body, "ok", ""},
			{name, body, "unknown", "computer_authority_repeated"},
			{"", body, "refused", "invalid_ingress_request"},
			{"other", `{"kind":1}`, "refused", "invalid_ingress_request"},
		} {
			if got := call(t, t.Context(), methods, name, row.operation, row.body); got.Status != row.status || got.Code != row.code {
				t.Fatal(name, row, got)
			}
		}
	}
	if len(r.applied) != 1 || len(r.acquired) != 1 || len(r.released) != 1 || r.reads != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	r := answering()
	methods := served(t, r)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range bodies() {
		out, err := methods[name].Handle(gone, envelope.Request{
			OperationID: name,
			Body:        json.RawMessage(body),
		})
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(name, out, err)
		}
		// Its operation ID is spent all the same.
		if again := call(t, t.Context(), methods, name, name, body); again.Status != "unknown" || again.Code != codeRepeated {
			t.Fatal(name, again)
		}
	}
	if r.asked() != 0 || r.reads != 0 {
		t.Fatalf("%+v", r)
	}
}

// A command that is over is answered with the settings also where its caller left
// meanwhile.
func TestACallerThatLeavesMeanwhileTakesNoAnswerAway(t *testing.T) {
	for name, body := range bodies() {
		r := answering()
		connection, leave := context.WithCancel(t.Context())
		r.during = leave
		if out := call(t, connection, served(t, r), name, "operation", body); out.Status != "ok" || r.asked() != 1 {
			t.Fatal(name, out)
		}
	}
}

// A failure of the owner or of the state after it is never a refusal.
func TestAFailedCommandIsNoRefusal(t *testing.T) {
	lost := errors.New("lost")
	for name, body := range bodies() {
		for _, r := range []*recorder{{fails: lost}, {lost: lost}} {
			out, err := served(t, r)[name].Handle(t.Context(), envelope.Request{
				OperationID: "operation",
				Body:        json.RawMessage(body),
			})
			// A release reads no settings.
			if r.lost != nil && name == releaseName {
				if err != nil || out.Status != "ok" || r.reads != 0 {
					t.Fatal(name, out, err)
				}
				continue
			}
			if out != nil || !errors.Is(err, lost) || r.asked() != 1 || r.fails != nil && r.reads != 0 {
				t.Fatal(name, out, err, r.reads)
			}
		}
	}
}

// still is a desktop that is open and at rest, beside a connector that never runs.
type still struct {
	capabilityport.Admissions
	capabilityport.AuthorityStarts
	capabilityport.OriginalStops
}

func (still) Facts() host.Facts        { return host.Facts{} }
func (still) State() connector.Process { return connector.Process{} }

// holds is the owner of the authority over slot, beside a desktop at rest.
func holds(targetSlot *slotcap.Capability) (reservations, *reservationcap.Capability) {
	ids := 0
	held := reservationcap.New(reservationcap.Deps{
		Desktop: still{},
		Starts:  still{},
		Stops:   still{},
		Slot:    targetSlot,
	})
	return authoritysvc.New(authoritysvc.Deps{
		Desktop: still{},
		Slot:    targetSlot,
		Timers:  connectorclient.Holds{},
		IDs:     freshIDs(func() string { ids++; return "hold-" + strconv.Itoa(ids) }),
	}), held
}

func reserved(t *testing.T, held *reservationcap.Capability) bool {
	t.Helper()
	return held.Held(t.Context())
}

// A hold whose answer is lost is known by nobody: it is given back at once, over a
// connection that stays, and what became of the call is not known by it.
func TestAHoldWhoseAnswerIsLostIsGivenBack(t *testing.T) {
	targetSlot, lost := slotcap.New(&sync.Mutex{}), errors.New("lost")
	owner, held := holds(targetSlot)
	taken := 0
	methods := opened(t, new(recorder), owner, func(context.Context) (*computerv1.SettingsState, error) {
		if reserved(t, held) || targetSlot.Busy() {
			taken++
		}
		return nil, lost
	})
	for i, kind := range []string{"check"} {
		out, err := methods[holdName].Handle(t.Context(), envelope.Request{
			OperationID: kind,
			Body:        json.RawMessage(`{"kind":"` + kind + `"}`),
		})
		if out != nil || !errors.Is(err, lost) || taken != i+1 || reserved(t, held) || targetSlot.Busy() {
			t.Fatal(kind, out, err, taken, reserved(t, held), targetSlot.Busy())
		}
		if again := call(t, t.Context(), methods, holdName, kind, `{"kind":"`+kind+`"}`); again.Status != "unknown" || again.Code != codeRepeated {
			t.Fatal(kind, again)
		}
	}
}

// A hold outlives its call and is its connection's: another one ends it no more than
// a stranger's name does, and is not told, and it ends with its own.
func TestAHoldIsOfTheConnectionItWasTakenOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		targetSlot := slotcap.New(&sync.Mutex{})
		owner, heldReservation := holds(targetSlot)
		methods := opened(t, new(recorder), owner, new(recorder).state)
		connection, end := context.WithCancel(t.Context())
		other, leave := context.WithCancel(t.Context())
		defer end()
		answers(t, call(t, connection, methods, holdName, "two", `{"kind":"check"}`), `{"status":"done","id":"hold-1",`+shownState+`}`)
		held := func(check bool) {
			t.Helper()
			if synctest.Wait(); reserved(t, heldReservation) || targetSlot.Busy() != check {
				t.Fatal(reserved(t, heldReservation), targetSlot.Busy())
			}
		}
		held(true)
		answers(t, call(t, other, methods, releaseName, "three", `{"id":"hold-1"}`), `{"status":"done"}`)
		answers(t, call(t, connection, methods, releaseName, "four", `{"id":"hold-9"}`), `{"status":"done"}`)
		leave()
		held(true)
		end()
		held(false)
	})
}
