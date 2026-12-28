package authority

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// recorder answers every command and notes what it was asked.
type recorder struct {
	applied  []service.ApplyCommand
	acquired []service.AcquireCommand
	released []service.ReleaseCommand
	change   service.ApplyResult
	hold     service.AcquireResult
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

func (r *recorder) Apply(_ context.Context, command service.ApplyCommand) (*service.ApplyResult, error) {
	r.applied = append(r.applied, command)
	return &r.change, r.answered()
}

func (r *recorder) Acquire(_ context.Context, command service.AcquireCommand) (*service.AcquireResult, error) {
	r.acquired = append(r.acquired, command)
	return &r.hold, r.answered()
}

func (r *recorder) Release(_ context.Context, command service.ReleaseCommand) (*service.ReleaseResult, error) {
	r.released = append(r.released, command)
	return &service.ReleaseResult{}, r.answered()
}

func (r *recorder) state(ctx context.Context) (*computerv1.SettingsState, error) {
	r.reads++
	return &computerv1.SettingsState{Sequence: "1", Served: "none"}, errors.Join(r.lost, ctx.Err())
}

func (r *recorder) asked() int { return len(r.applied) + len(r.acquired) + len(r.released) }

// opened are the methods over owner, opened as boot does.
func opened(t *testing.T, owner Owner, state func(context.Context) (*computerv1.SettingsState, error)) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner, state).Register(server)
	methods, err := rpc.Bind(server, invocation.Name, computerv1connect.AuthorityServiceChangeAuthorityProcedure,
		computerv1connect.AuthorityServiceHoldAuthorityProcedure, computerv1connect.AuthorityServiceReleaseAuthorityProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(methods, fence.New().Claim)
}

func served(t *testing.T, owner *recorder) map[string]envelope.Method {
	t.Helper()
	return opened(t, owner, owner.state)
}

// answering is a recorder whose answers have the shapes of the wire.
func answering() *recorder {
	return &recorder{change: service.ApplyResult{Status: service.Done}, hold: service.AcquireResult{Status: service.Refused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}}
}

const (
	changeName, holdName, releaseName = "computer.authority.change", "computer.authority.hold", "computer.authority.release"

	shownState = `"state":{"sequence":"1","served":"none"}`
	renaming   = `{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","revision":"7","input":"{\"name\":\"a\"}"}}`
)

func bodies() map[string]string {
	return map[string]string{changeName: renaming, holdName: `{"kind":"update"}`, releaseName: `{"id":"hold"}`}
}

func call(t *testing.T, connection context.Context, methods map[string]envelope.Method, name, operation, body string) *envelope.Outcome {
	t.Helper()
	out, err := methods[name].Handle(connection, envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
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
		for _, row := range []struct{ operation, body, status, code string }{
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
		out, err := methods[name].Handle(gone, envelope.Request{OperationID: name, Body: json.RawMessage(body)})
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
			out, err := served(t, r)[name].Handle(t.Context(), envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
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
	capability.AuthorityDesktop
	capability.ExecutionConnector
	capability.OriginalStops
}

func (still) Closed() bool                   { return false }
func (still) AgentActive() bool              { return false }
func (still) Running() bool                  { return false }
func (still) Starting() bool                 { return false }
func (still) QuietForUpdate() (func(), bool) { return func() {}, true }

// holds is the owner of the authority over slot, beside a desktop at rest.
func holds(slot *admission.Slot) *service.Service {
	ids := 0
	return service.New(service.Dependencies{Desktop: still{}, Connector: still{}, Stops: still{}, Slot: slot,
		Executing: func() bool { return false }, AfterFunc: context.AfterFunc,
		NewID: func() string { ids++; return "hold-" + strconv.Itoa(ids) }})
}

func reserved(t *testing.T, owner *service.Service) bool {
	t.Helper()
	got, err := owner.Taken(t.Context(), service.TakenQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return got.Taken
}

// A hold whose answer is lost is known by nobody: it is given back at once, over a
// connection that stays, and what became of the call is not known by it.
func TestAHoldWhoseAnswerIsLostIsGivenBack(t *testing.T) {
	slot, lost := new(admission.Slot), errors.New("lost")
	owner := holds(slot)
	taken := 0
	methods := opened(t, owner, func(context.Context) (*computerv1.SettingsState, error) {
		if reserved(t, owner) || slot.Busy() {
			taken++
		}
		return nil, lost
	})
	for i, kind := range []string{"update", "check"} {
		out, err := methods[holdName].Handle(t.Context(), envelope.Request{OperationID: kind, Body: json.RawMessage(`{"kind":"` + kind + `"}`)})
		if out != nil || !errors.Is(err, lost) || taken != i+1 || reserved(t, owner) || slot.Busy() {
			t.Fatal(kind, out, err, taken, reserved(t, owner), slot.Busy())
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
		slot := new(admission.Slot)
		owner := holds(slot)
		methods := opened(t, owner, new(recorder).state)
		connection, end := context.WithCancel(t.Context())
		other, leave := context.WithCancel(t.Context())
		defer end()
		answers(t, call(t, connection, methods, holdName, "one", `{"kind":"update"}`), `{"status":"done","id":"hold-1",`+shownState+`}`)
		answers(t, call(t, connection, methods, holdName, "two", `{"kind":"check"}`), `{"status":"done","id":"hold-2",`+shownState+`}`)
		held := func(update, check bool) {
			t.Helper()
			if synctest.Wait(); reserved(t, owner) != update || slot.Busy() != check {
				t.Fatal(reserved(t, owner), slot.Busy())
			}
		}
		held(true, true)
		answers(t, call(t, other, methods, releaseName, "three", `{"id":"hold-1"}`), `{"status":"done"}`)
		answers(t, call(t, connection, methods, releaseName, "four", `{"id":"hold-9"}`), `{"status":"done"}`)
		leave()
		held(true, true)
		answers(t, call(t, connection, methods, releaseName, "five", `{"id":"hold-1"}`), `{"status":"done"}`)
		held(false, true)
		end()
		held(false, false)
	})
}
