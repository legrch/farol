//go:build darwin || linux

package engine

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

const thread = "conversation-status"

// route sends one chat.route effect and answers its typed data.
func route[T any](e *engine, method, shape string, body any, operation string) T {
	e.t.Helper()
	return data[T](e.t, shape, e.ok("chat.route."+method, body, operation))
}

// asked is the request of the turn a test sends twice: the same page request.
func asked() wire.ChatRouteReceive {
	return wire.ChatRouteReceive{Thread: thread, Key: digest("what does the status file say"), Binding: digest("binding"), Mentions: []wire.ChatRouteMention{}}
}

func intent(turn string) wire.ChatRouteAdmit {
	return wire.ChatRouteAdmit{Turn: turn, Intent: digest("intent")}
}

// sentTurn takes a turn of the thread to its one pressed Send and answers it and
// its epoch.
func (e *engine) sentTurn() (wire.ChatRouteReceived, string) {
	e.t.Helper()
	got := route[wire.ChatRouteReceived](e, "receive", "ChatRouteReceived", asked(), "receive")
	route[wire.Empty](e, "admit", "Empty", intent(got.Turn), "admit")
	begun := route[wire.ChatRouteBegun](e, "begin", "ChatRouteBegun", wire.ChatRouteTurn{Turn: got.Turn}, "begin")
	route[wire.ChatRouteStarted](e, "start", "ChatRouteStarted", wire.ChatRouteTurn{Turn: got.Turn}, "start")
	granted := route[wire.ChatRouteGranted](e, "grant", "ChatRouteGranted", wire.ChatRouteGrant{Turn: got.Turn, Epoch: begun.Epoch}, "grant")
	if granted.Permit != "granted" {
		e.t.Fatalf("permit: %s", granted.Permit)
	}
	if reported := route[wire.ChatRouteReported](e, "report", "ChatRouteReported", wire.ChatRouteReport{Turn: got.Turn, Epoch: begun.Epoch, Grant: granted.Grant, Activation: "pressed"}, "report"); !reported.Accepted {
		e.t.Fatal("the pressed Send was not accepted")
	}
	return got, begun.Epoch
}

// resent requires that the request of a sent turn is never admitted again.
func (e *engine) resent(operation string) {
	e.t.Helper()
	got := route[wire.ChatRouteReceived](e, "receive", "ChatRouteReceived", asked(), "receive-"+operation)
	if code := e.refused("chat.route.admit", intent(got.Turn), operation); code != "FAROL_TURN_ALREADY_SUBMITTED" {
		e.t.Fatalf("the sent request was refused as %q", code)
	}
}

// tasks reads the live tasks by their identity.
func (e *engine) tasks() map[string]wire.TaskRegistryTask {
	e.t.Helper()
	state := data[wire.TaskRegistryState](e.t, "TaskRegistryState", e.ok("task.registry.read", wire.Empty{}, ""))
	byID := map[string]wire.TaskRegistryTask{}
	for _, task := range state.Tasks {
		byID[task.TaskId] = task
	}
	return byID
}

// A routed turn with one tool call, from the page's request to its answer: the
// call and its output cross as IDs and digests, the thread's task follows the
// turn and the same request is never sent a second time, in this run or after a
// restart. The route's own rules are covered in modules/chat/desktop/route.
func TestARoutedTurnCallsAToolAnswersAndIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	publication := e.approve(fx.workspace, "read")
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	got, epoch := e.sentTurn()
	if task := e.tasks()[thread]; task.Lifecycle != "running" || !task.TurnInFlight {
		t.Fatalf("the thread's task during its turn: %+v", task)
	}

	// The page asks for one tool; the connector serves it.
	call := route[wire.ChatRouteCalled](e, "call", "ChatRouteCalled", wire.ChatRouteCall{Turn: got.Turn, Request: "tool-1", Digest: digest("call")}, "call")
	// The page's request for it, delivered again, makes no second call.
	if code := e.refused("chat.route.call", wire.ChatRouteCall{Turn: got.Turn, Request: "tool-1", Digest: digest("call")}, "call-again"); code != "FAROL_TOOL_CALL_STATE_INVALID" {
		t.Fatalf("the repeated request: %s", code)
	}
	c := e.connect(publication, "runtime-route")
	c.discover()
	read := c.read("status.txt")
	route[wire.Empty](e, "finish", "Empty", wire.ChatRouteRound{Turn: got.Turn, Round: got.Round}, "finish")
	digestOfOutput := digest(read.Text)
	next := route[wire.ChatRouteOutput](e, "output", "ChatRouteOutput", wire.ChatRouteReplay{Turn: got.Turn, Key: asked().Key, Binding: asked().Binding,
		Calls: []wire.ChatRouteEcho{{Id: call.CallId, Digest: &[]string{digest("call")}[0]}}, Outputs: []wire.ChatRouteEcho{{Id: call.CallId, Digest: &digestOfOutput}}}, "output")
	if next.CallId != call.CallId || next.Round == got.Round || next.Host != nil {
		t.Fatalf("the output was not taken: %+v", next)
	}
	route[wire.Empty](e, "deliver", "Empty", wire.ChatRouteDeliver{Turn: got.Turn, Answer: true}, "deliver")
	settled := route[wire.ChatRouteSettled](e, "settle", "ChatRouteSettled", wire.ChatRouteSettle{Turn: got.Turn, Page: "completed", Matches: true}, "settle")
	if settled.Host != "completed" || !settled.Acknowledge {
		t.Fatalf("settled: %+v", settled)
	}
	if task := e.tasks()[thread]; task.TurnInFlight || task.Lifecycle != "idle" {
		t.Fatalf("the thread's task after its turn (epoch %s): %+v", epoch, task)
	}
	e.resent("admit-again")

	e.kill(t)
	restarted := fx.start(t)
	restarted.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
	if task := restarted.tasks()[thread]; task.TurnInFlight || task.Lifecycle != "idle" {
		t.Fatalf("the thread's task after a restart: %+v", task)
	}
	restarted.resent("admit-after-restart")
}

// The owner's tasks: one admitted, begun, launched and cancelled, one left
// running when the engine is killed. The next run reads both back and ends
// neither as completed.
func TestTheTaskRegistryIsReadBackAfterARestart(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	change := func(method, operation string, body any) wire.TaskRegistryTask {
		t.Helper()
		changed := data[wire.TaskRegistryChange](t, "TaskRegistryChange", e.ok("task.registry."+method, body, operation))
		if changed.Task == nil {
			t.Fatalf("%s changed no task", method)
		}
		return *changed.Task
	}
	running := func(name string) wire.TaskRegistryTurn {
		t.Helper()
		task := change("admit", "admit-"+name, wire.TaskRegistryAdmit{Origin: "owner"})
		turn := wire.TaskRegistryTurn{TaskId: task.TaskId, TurnId: task.TurnId, Epoch: "1"}
		change("begin", "begin-"+name, turn)
		if launched := change("launch", "launch-"+name, turn); launched.Lifecycle != "running" || !launched.TurnInFlight {
			t.Fatalf("launched: %+v", launched)
		}
		return turn
	}
	cancelled, left := running("cancelled"), running("left")
	ticket := data[wire.TaskRegistryTicket](t, "TaskRegistryTicket", e.ok("task.registry.cancel", cancelled, "cancel"))
	if done := change("cancelled", "cancelled", wire.TaskRegistryCancelled{Ticket: ticket.Ticket, Epoch: "1", Result: "cancelled"}); done.Lifecycle != "cancelled" {
		t.Fatalf("cancelled: %+v", done)
	}
	// The turn's own end, which comes later, keeps it cancelled.
	if done := change("settle", "settle", wire.TaskRegistrySettle{TaskId: cancelled.TaskId, TurnId: cancelled.TurnId, Epoch: "1", Result: "completed"}); done.Lifecycle != "cancelled" || done.TurnInFlight {
		t.Fatalf("settled after Cancel: %+v", done)
	}

	e.kill(t)
	next := fx.start(t)
	next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
	tasks := next.tasks()
	if got := tasks[cancelled.TaskId]; got.Lifecycle != "cancelled" || got.TurnInFlight {
		t.Fatalf("the cancelled task: %+v", got)
	}
	// Nobody saw how the other turn ended.
	if got := tasks[left.TaskId]; got.Lifecycle != "outcome_unknown" || got.TurnInFlight {
		t.Fatalf("the task left running: %+v", got)
	}
	if code := next.refused("task.registry.launch", left, "launch-again"); code == "" {
		t.Fatal("the turn left running could be launched again")
	}
}
