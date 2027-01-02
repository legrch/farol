package connection

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// recorder answers every command and remembers what it was asked.
type recorder struct {
	calls []any
	// until is the deadline of the newest call, over its end.
	until time.Time
	over  error
	// outcome is what a command answers; Done where none is set.
	outcome connection.Outcome
	run     string
	folders *connector.LaunchWithdrawal
	step    connection.Step
	connect connection.Connected
	watched connectioncap.WatchResult
	// fails is what every command fails with, lost what a read of the state does.
	fails error
	lost  error
	reads int
	// asked, where set, runs while the owner has a command.
	asked func()
}

func (r *recorder) note(ctx context.Context, command any) error {
	r.calls = append(r.calls, command)
	r.until, _ = ctx.Deadline()
	r.over = ctx.Err()
	if r.asked != nil {
		r.asked()
	}
	return r.fails
}

func (r *recorder) answer() connection.Outcome {
	out := r.outcome
	var none connectioncap.Status
	if out.Status == none {
		out.Status = connectioncap.Done
	}
	return out
}

func (r *recorder) Start(ctx context.Context, c connectioncap.StartCommand) connection.Outcome {
	r.note(ctx, c)
	return r.answer()
}
func (r *recorder) Stop(ctx context.Context, c connectioncap.StopCommand) *connectioncap.StopResult {
	r.note(ctx, c)
	return &connectioncap.StopResult{Outcome: r.answer()}
}
func (r *recorder) Connect(ctx context.Context, c connectioncap.ConnectCommand) connection.Connected {
	r.note(ctx, c)
	out := r.connect
	out.Outcome, out.Step = r.answer(), r.step
	if out.Step == "" {
		out.Step = "complete"
	}
	return out
}
func (r *recorder) Watch(ctx context.Context, after uint64) *connectioncap.WatchResult {
	r.note(ctx, after)
	out := r.watched
	return &out
}
func (r *recorder) Signal(ctx context.Context, event connectioncap.Event) { r.note(ctx, event) }
func (r *recorder) Launch(ctx context.Context, c connectioncap.LaunchCommand) (*connectioncap.LaunchResult, error) {
	return &connectioncap.LaunchResult{
		Outcome: r.answer(),
		Run:     r.run,
		Folders: r.folders,
	}, r.note(ctx, c)
}
func (r *recorder) Supersede()                      { r.note(context.Background(), superseded{}) }
func (r *recorder) Close(ctx context.Context) error { return r.note(ctx, closed{}) }
func (r *recorder) Commanded(ctx context.Context, answered bool) {
	r.note(ctx, commanded{answered})
}

// The words that carry no command of their own, as the recorder keeps them.
type (
	superseded struct{}
	closed     struct{}
	commanded  struct {
		answered bool
	}
)

// shownState is the state of every answer as the desktop reads it.
const shownState = `"state":{"sequence":"1","served":"none"}`

func (r *recorder) state(ctx context.Context) (*computerv1.SettingsState, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r.reads++
	return &computerv1.SettingsState{
		Sequence: "1",
		Served:   "none",
	}, r.lost
}

// hooks are what boot gives the methods beside the owner.
type hooks struct {
	claim   func(string) error
	abandon func()
}

// opened are the methods over owner, opened as boot does.
func opened(t *testing.T, owner *recorder, h hooks) map[string]envelope.Method {
	t.Helper()
	return over(t, New(owner, owner.state), h)
}

func over(t *testing.T, typed *Server, h hooks) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	typed.Register(server)
	methods, err := rpc.Bind(server, invocation.Name,
		computerv1connect.ConnectionServiceStartProcedure, computerv1connect.ConnectionServiceStopProcedure,
		computerv1connect.ConnectionServiceConnectProcedure, computerv1connect.ConnectionServiceSignalProcedure,
		computerv1connect.ConnectionServiceResumeProcedure, computerv1connect.ConnectionServiceObserveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	if h.claim == nil {
		h.claim = fence.New().Claim
	}
	return Methods(methods, h.claim, h.abandon)
}

func served(t *testing.T, owner *recorder) map[string]envelope.Method {
	t.Helper()
	return opened(t, owner, hooks{})
}

func call(t *testing.T, methods map[string]envelope.Method, method, operation, body string) *envelope.Outcome {
	t.Helper()
	out, err := methods[method].Handle(context.Background(), envelope.Request{
		OperationID: operation,
		Body:        json.RawMessage(body),
	})
	if err != nil || out == nil {
		t.Fatal(method, out, err)
	}
	return out
}

// answers checks the exact JSON of an answer.
func answers(t *testing.T, out *envelope.Outcome, want string) {
	t.Helper()
	if out.Status != "ok" || string(out.Data) != want {
		t.Fatalf("%s %s\n got %s\nwant %s", out.Status, out.Code, out.Data, want)
	}
}

func soon() string { return strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10) }

// effects is one admitted body of every command.
var effects = map[string]string{
	"computer.connector.start":   `{"kind":"start"}`,
	"computer.connector.stop":    `{"kind":"owner"}`,
	"computer.connector.connect": `{"tunnelId":"t","revision":"1","computerId":"desktop"}`,
	"computer.connector.signal":  `{"kind":"wake"}`,
	"computer.resume.signal":     `{"kind":"answered"}`,
}

const observation = "computer.connector.observe"

func TestEveryMethodIsServedBesideTheOthers(t *testing.T) {
	methods := served(t, &recorder{})
	if len(methods) != len(effects)+1 {
		t.Fatal(len(methods))
	}
	for name, method := range methods {
		_, effect := effects[name]
		if !method.Concurrent || wire.RequiresOperationID(name) != effect {
			t.Error(name)
		}
	}
}

// One method tells the owner that the desktop is gone.
func TestOnlyAStartIsAbandonedWithTheDesktop(t *testing.T) {
	owner, told := &recorder{}, 0
	for name, method := range opened(t, owner, hooks{abandon: func() { told++ }}) {
		if (method.PeerGone != nil) != (name == "computer.connector.start") {
			t.Fatal(name, "and the end of the pipe")
		}
		if method.PeerGone != nil {
			method.PeerGone()
		}
	}
	if told != 1 || len(owner.calls) != 0 {
		t.Fatal(told, owner.calls)
	}
}

func TestNoCommandRunsWithoutItsShapeAndAFreshOperation(t *testing.T) {
	claims := 0
	owner := &recorder{}
	methods := opened(t, owner, hooks{claim: func(id string) error {
		claims++
		if id == "used" {
			return fence.ErrReused
		}
		return errors.New("no more")
	}})
	for name, body := range effects {
		for _, row := range []struct {
			operation string
			body      string
			status    string
			code      string
		}{
			{"used", body, "unknown", codeRepeated}, {"fresh", body, "refused", ""}, {"", body, "refused", ""},
			{"used", `{"kind":"other"}`, "refused", ""}, {"used", `{}`, "refused", ""},
		} {
			got := call(t, methods, name, row.operation, row.body)
			if got.Status != row.status || row.code != "" && got.Code != row.code {
				t.Fatal(name, row, got)
			}
		}
	}
	if claims != 2*len(effects) || len(owner.calls) != 0 || owner.reads != 0 {
		t.Fatal(claims, owner.calls, owner.reads)
	}
	for _, body := range []string{`{"after":"0","deadlineMillis":"1"}`, `{"after":"0"}`} {
		if got := call(t, methods, observation, "", body); got.Status == "ok" || len(owner.calls) != 0 {
			t.Fatal(body, got)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	gone, leave := context.WithCancel(t.Context())
	leave()
	bodies := map[string]string{observation: `{"after":"0","deadlineMillis":"` + soon() + `"}`}
	for name, body := range effects {
		bodies[name] = body
	}
	for name, body := range bodies {
		request := envelope.Request{Body: json.RawMessage(body)}
		if _, effect := effects[name]; effect {
			request.OperationID = "left-" + name
		}
		out, err := methods[name].Handle(gone, request)
		if out != nil || !errors.Is(err, context.Canceled) || len(owner.calls) != 0 || owner.reads != 0 {
			t.Fatal(name, out, err, owner.calls)
		}
		// Its operation ID is spent all the same.
		if request.OperationID != "" {
			if out := call(t, methods, name, request.OperationID, body); out.Status != "unknown" || out.Code != codeRepeated {
				t.Fatal(name, out)
			}
		}
	}
}

// What the owner or the settings fail with is no refusal: the outcome is then
// not known.
func TestAFailureIsNoAnswer(t *testing.T) {
	lost := errors.New("lost")
	for name, body := range effects {
		var fails []*recorder
		// Of the words to the owner only the close can fail.
		if name == "computer.resume.signal" {
			body, fails = `{"kind":"close"}`, []*recorder{{fails: lost}}
		}
		if slices.Contains([]string{"computer.connector.start", "computer.connector.stop", "computer.connector.connect"}, name) {
			fails = append(fails, &recorder{lost: lost})
		}
		for _, owner := range fails {
			out, err := served(t, owner)[name].Handle(t.Context(), envelope.Request{
				OperationID: "operation",
				Body:        json.RawMessage(body),
			})
			if out != nil || !errors.Is(err, lost) {
				t.Fatal(name, out, err)
			}
		}
	}
}
