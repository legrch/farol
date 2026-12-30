package task_test

// CPU aggregate: real Task Owner/reservation contract, Root mapping, Computer
// process service and Claude adapter. Storage publication and native child are
// scripted ports. Native persistence, confinement and installed CLI remain unproved.
import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskReservationTestMemory struct {
	*taskfixture.TaskRuntimeTestMemory
	calls int
	mode  string
	last  task.NativeReservation
}

func (j *taskReservationTestMemory) ReserveNative(_ context.Context, in task.NativeReservation) (*repo.ReservationReceipt, error) {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	j.calls++
	j.last = in
	op, ok := j.Ops[in.OperationID]
	if !ok || !in.Matches(op.Intent) || j.Snapshot == nil || j.Snapshot.Pending != in.OperationID {
		return nil, task.ErrIdentity
	}
	if op.Reservation != (task.NativeReservation{}) {
		return nil, errors.New("owner should retain prior reservation")
	}
	if j.mode == "before" {
		return nil, task.ErrUnknown
	}
	op.Reservation = in
	j.Ops[in.OperationID] = op
	if j.mode == "after" {
		return nil, task.ErrUnknown
	}
	return &repo.ReservationReceipt{Status: repo.Reserved, Intent: in}, nil
}

func taskReservationDefault(t *testing.T, f *taskClaudeFixture) {
	t.Helper()
	claudeOf(f.inputs).Process.(*ClaudeProcessInputs).Reservations = nil
	var err error
	f.ingress, err = container.NewTaskIngress(f.inputs, controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"})
	if err != nil {
		t.Fatal(err)
	}
}

func taskReservationSetup(t *testing.T) (*taskClaudeFixture, *taskReservationTestMemory) {
	t.Helper()
	f := taskClaudeSetup(t)
	j := &taskReservationTestMemory{TaskRuntimeTestMemory: f.task.journal}
	var err error
	f.task.owner, err = taskrepo.New(j, "task")
	if err != nil {
		t.Fatal(err)
	}
	f.task.selectRoute(1)
	f.selectInvocation("create-1", false)
	taskReservationDefault(t, f)
	return f, j
}

func taskReservationOriginal(in task.NativeReservation) processdomain.Intent {
	b, s := in.Admission, in.Seal
	return processdomain.Intent{OperationID: in.OperationID,
		Binding:  authority.Binding{Identity: authority.Identity{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch}, ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		Seal:     processsvc.Seal{Digest: s.Digest, WorkspaceID: s.WorkspaceID, Root: s.Root, Cwd: s.Cwd, RootIdentity: authority.RootIdentity{Device: s.RootIdentity.Device, Inode: s.RootIdentity.Inode}, Write: s.Write},
		Deadline: time.Unix(0, in.DeadlineUnixNano)}
}

func TestTaskReservationDefaultClaudeCreateAndExactResume(t *testing.T) {
	f, j := taskReservationSetup(t)
	first := taskWireTestConnect(t, f.ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, first.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	if j.calls != 1 || f.native.starts != 1 || f.native.reservations != 0 || !f.native.deadline.Equal(time.Unix(0, j.last.DeadlineUnixNano)) {
		t.Fatal("missing same-owner reservation", j.calls, f.native.starts)
	}
	original := j.last
	adapter, err := container.TaskReservation(f.task.route)
	if err != nil {
		t.Fatal(err)
	}
	retained, err := adapter.Reserve(context.Background(), taskReservationOriginal(original))
	if err != nil || retained == nil || retained.Status != computerrepo.Existing || j.calls != 1 {
		t.Fatal("repeat granted another publication", retained, err)
	}
	taskfixture.TaskWireTestData[wire.TaskStatus](t, first.Call("task.observe", "", "{}"), "TaskStatus")
	completed := taskfixture.TaskWireTestData[wire.TaskDispatch](t, first.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !completed.Retained || completed.Text != "Retained Claude result" {
		t.Fatal(completed)
	}
	old := f.native
	f.clock.now = f.clock.now.Add(time.Hour)
	f.task.selectRoute(2)
	f.selectInvocation("resume-2", true)
	taskReservationDefault(t, f)
	next := taskWireTestConnect(t, f.ingress)
	mutation := taskfixture.TaskWireTestData[wire.TaskMutation](t, next.Call("task.resume", "resume-2", `{"dispatchId":"create-1","message":"followup"}`), "TaskMutation")
	if mutation.Receipt.Reference.SessionId == nil || *mutation.Receipt.Reference.SessionId != taskClaudeSession || mutation.Receipt.Reference.InvocationId == nil || *mutation.Receipt.Reference.InvocationId != "resume-2" {
		t.Fatal("provider identity changed", mutation)
	}
	if j.calls != 2 || j.last.OperationID != "resume-2" || j.last.Admission.TaskEpoch != 2 || j.last.DeadlineUnixNano <= original.DeadlineUnixNano || f.native.starts != 1 || f.native.reservations != 0 || old.starts != 1 {
		t.Fatal("resume reminted old reservation")
	}
	taskfixture.TaskWireTestData[wire.TaskStatus](t, next.Call("task.observe", "", "{}"), "TaskStatus")
	final := taskfixture.TaskWireTestData[wire.TaskDispatch](t, next.Call("task.result", "", `{"dispatchId":"resume-2"}`), "TaskDispatch")
	if !final.Retained || final.Text != "Retained resumed result" || len(f.outputs) != 2 {
		t.Fatal("resume did not preserve streamed and final results", final)
	}
}

func TestTaskReservationPublicationUnknownPreventsClaudeSpawn(t *testing.T) {
	for _, mode := range []string{"before", "after"} {
		t.Run(mode, func(t *testing.T) {
			f, j := taskReservationSetup(t)
			j.mode = mode
			p := taskWireTestConnect(t, f.ingress)
			for _, op := range []string{"create-1", "create-1", "replacement-2"} {
				out := p.Call("task.create", op, `{"message":"initial"}`)
				if out.Result == nil || out.Result.Status == "ok" {
					t.Fatal("publication unknown was accepted", out)
				}
			}
			if j.calls != 1 || f.native.prepares != 1 || f.native.starts != 0 || f.native.reservations != 0 {
				t.Fatal("duplicate preparation/publication/spawn", j.calls, f.native)
			}
			// A fresh Root facade after a backend restart can only inspect retained proof.
			owner, err := taskrepo.New(j, "task")
			if err != nil {
				t.Fatal(err)
			}
			route, err := owner.Select(f.task.route.Selection())
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := container.TaskReservation(route)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := adapter.Reserve(context.Background(), taskReservationOriginal(j.last))
			if mode == "after" {
				if err != nil || receipt == nil || receipt.Status != computerrepo.Existing {
					t.Fatal("lost ACK recovery", receipt, err)
				}
			} else if err == nil || receipt != nil {
				t.Fatal("absence authorized replay", receipt, err)
			}
			if j.calls != 1 || f.native.starts != 0 {
				t.Fatal("reload republished")
			}
		})
	}
}

func TestTaskReservationMappingRefusesChangedOrUnrepresentableIntent(t *testing.T) {
	f, j := taskReservationSetup(t)
	p := taskWireTestConnect(t, f.ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	adapter, err := container.TaskReservation(f.task.route)
	if err != nil {
		t.Fatal(err)
	}
	original := taskReservationOriginal(j.last)
	for name, mutate := range map[string]func(*processdomain.Intent){
		"zero":      func(i *processdomain.Intent) { i.Deadline = time.Time{} },
		"pre-epoch": func(i *processdomain.Intent) { i.Deadline = time.Unix(-1, 0) },
		"overflow":  func(i *processdomain.Intent) { i.Deadline = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC) },
		"deadline":  func(i *processdomain.Intent) { i.Deadline = i.Deadline.Add(time.Nanosecond) },
		"turn":      func(i *processdomain.Intent) { i.Binding.TurnID = "other" },
		"seal":      func(i *processdomain.Intent) { i.Seal.Write = !i.Seal.Write },
	} {
		t.Run(name, func(t *testing.T) {
			in := original
			mutate(&in)
			out, err := adapter.Reserve(context.Background(), in)
			if err == nil || out != nil {
				t.Fatal("changed intent accepted", out, err)
			}
		})
	}
	if j.calls != 1 || f.native.starts != 1 {
		t.Fatal("validation touched storage/effect")
	}
}

func TestTaskReservationRefusalCodesStayExact(t *testing.T) {
	for _, route := range []*taskrepo.Route{nil, {}} {
		adapter, err := container.TaskReservation(route)
		if err == nil || err.Error() != "TASK_RUNTIME_RESERVATION_UNAVAILABLE" {
			t.Fatal("unselected route published", adapter, err)
		}
		runtimeFailure(t, err, "TASK_RUNTIME_RESERVATION_UNAVAILABLE")
	}
	f, j := taskReservationSetup(t)
	p := taskWireTestConnect(t, f.ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	adapter, err := container.TaskReservation(f.task.route)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, canceled} {
		out, err := adapter.Reserve(ctx, taskReservationOriginal(j.last))
		if out != nil {
			t.Fatal("dead context published", out)
		}
		runtimeFailure(t, err, "TASK_RUNTIME_RESERVATION_UNKNOWN")
	}
	// The retained intent is echoed with the caller's own deadline value.
	original := taskReservationOriginal(j.last)
	out, err := adapter.Reserve(context.Background(), original)
	if err != nil || out.Status != computerrepo.Existing || out.Intent != original {
		t.Fatal("echo changed the intent", out, err)
	}
}

// taskReservationScript is a selected route that answers one controlled way.
type taskReservationScript struct {
	status repo.ReservationStatus
	err    error
	change bool
	calls  int
	last   task.NativeReservation
}

func (r *taskReservationScript) Selection() task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}
}

func (r *taskReservationScript) ReserveNative(_ context.Context, in task.NativeReservation) (*repo.ReservationReceipt, error) {
	r.calls++
	r.last = in
	if r.err != nil {
		return nil, r.err
	}
	if r.change {
		in.Seal.Write = !in.Seal.Write
	}
	return &repo.ReservationReceipt{Status: r.status, Intent: in}, nil
}

// Only Reserved and Existing are answers. Everything else reaches the process
// service as one bare refusal that carries no Task cause and no receipt.
func TestTaskReservationAnswersOnlyReservedOrExisting(t *testing.T) {
	original := processdomain.Intent{OperationID: "operation",
		Binding:  authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1}, ParticipantID: "participant", TurnID: "turn"},
		Seal:     processsvc.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "writer", Root: "/writer", Cwd: "/writer", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}},
		Deadline: time.Now().Add(time.Hour)}
	for status, want := range map[repo.ReservationStatus]computerrepo.ReservationStatus{repo.Reserved: computerrepo.Reserved, repo.Existing: computerrepo.Existing} {
		route := &taskReservationScript{status: status}
		adapter, err := container.TaskReservation(route)
		if err != nil {
			t.Fatal(err)
		}
		out, err := adapter.Reserve(context.Background(), original)
		if err != nil || out == nil || out.Status != want || out.Intent != original || route.calls != 1 || route.last.DeadlineUnixNano != original.Deadline.UnixNano() {
			t.Fatal(status, out, err, route.last)
		}
	}
	for name, route := range map[string]*taskReservationScript{
		"journal failure":  {err: errors.New("private")},
		"unknown status":   {status: "other"},
		"empty status":     {},
		"changed intent":   {status: repo.Reserved, change: true},
		"changed existing": {status: repo.Existing, change: true},
	} {
		adapter, err := container.TaskReservation(route)
		if err != nil {
			t.Fatal(err)
		}
		out, err := adapter.Reserve(context.Background(), original)
		if out != nil || route.calls != 1 || errors.Is(err, task.ErrUnknown) || errors.Unwrap(err) != nil || err == nil || err.Error() != "TASK_RUNTIME_RESERVATION_UNKNOWN" {
			t.Fatal(name, out, err)
		}
		runtimeFailure(t, err, "TASK_RUNTIME_RESERVATION_UNKNOWN")
	}
}
