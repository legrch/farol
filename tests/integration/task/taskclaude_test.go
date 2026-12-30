package task_test

// CPU composition: real Task Owner/Service, admission peer, Computer execution
// lease/Service/contract, process peer and Claude Host/parser. Native preparation,
// child output, reservations, route qualification and persistence are controlled
// in-memory boundaries. No CLI, subprocess, filesystem or account is qualified.
import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"

	processclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/admission"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	claude "github.com/legrch/farol/apps/engine/modules/task/infra/clients/claude"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/taskfixture"
)

const taskClaudeSession = "12345678-1234-1234-1234-123456789abc"

const taskClaudeInit = `{"type":"system","subtype":"init","session_id":"12345678-1234-1234-1234-123456789abc","cwd":"/fixture/writer","model":"selected-runtime-model","permissionMode":"default"}` + "\n"

const taskClaudeDelta = `{"type":"assistant","session_id":"12345678-1234-1234-1234-123456789abc","message":{"content":[{"type":"text","text":"Useful partial"},{"type":"thinking","thinking":"PRIVATE_REASONING"}]}}` + "\n"

const taskClaudeFinal = `{"type":"result","subtype":"success","session_id":"12345678-1234-1234-1234-123456789abc","is_error":false,"permission_denials":[],"result":"Retained Claude result"}` + "\n"

type taskClaudeAccess struct {
	*accessrepo.Repository
	calls int
	fail  bool
}

func (a *taskClaudeAccess) WithSnapshot(ctx context.Context, id string, f func(computerport.AccessSnapshot) error) error {
	a.calls++
	if a.fail {
		return errors.New("controlled access unknown")
	}
	return a.Repository.WithSnapshot(ctx, id, f)
}

type taskClaudeNative struct {
	operation, message                                  string
	resume                                              bool
	t                                                   *testing.T
	scope                                               processclient.Scope
	invocation                                          processsvc.Invocation
	prepares, reservations, starts, reads               int
	frames                                              []string
	offset                                              uint64
	deadline                                            time.Time
	beforeSpawn                                         func()
	unknownStart, unknownReservation, unverifiedCleanup bool
}

func (n *taskClaudeNative) Scope() processclient.Scope { return n.scope }

func (n *taskClaudeNative) Prepare(_ context.Context, v processsvc.Invocation) (processclient.Selected, error) {
	n.prepares++
	flag := "--session-id"
	if n.resume {
		flag = "--resume"
	}
	want := []string{"--print", "--output-format", "stream-json", "--verbose", flag, taskClaudeSession, "--model", "selected-runtime-model", "--permission-mode", "default", "--permission-prompts", "none", "--effort", "high"}
	if n.prepares != 1 || v.RuntimeID != "controlled-cli" || v.SessionID != taskClaudeSession || v.ModelID != "selected-runtime-model" || v.AdmissionID != "authority" || !reflect.DeepEqual(v.Arguments, want) || string(v.Input) != n.message+"\n" {
		n.t.Fatal("foreign or duplicate invocation", v)
	}
	n.invocation = v.Clone()
	return n, nil
}

func (n *taskClaudeNative) Invocation() processsvc.Invocation { return n.invocation.Clone() }

func (n *taskClaudeNative) Seal() processsvc.Seal {
	return processsvc.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: n.scope.WorkspaceID, Root: n.scope.Root, Cwd: n.scope.Cwd, RootIdentity: n.scope.RootIdentity}
}

func (n *taskClaudeNative) Reserve(_ context.Context, i processdomain.Intent) (*computerrepo.ProcessReceipt, error) {
	n.reservations++
	if n.reservations != 1 || i.OperationID != n.operation || i.Seal != n.Seal() {
		n.t.Fatal("foreign or duplicate reservation", i)
	}
	if n.unknownReservation {
		return nil, errors.New("controlled publication unknown")
	}
	return &computerrepo.ProcessReceipt{Status: computerrepo.Reserved, Intent: i}, nil
}

func (n *taskClaudeNative) Spawn(ctx context.Context, q processclient.Spawn) (processclient.Child, error) {
	n.deadline = q.Deadline
	if n.beforeSpawn != nil {
		n.beforeSpawn()
	}
	if err := q.Check(ctx); err != nil {
		return nil, &processdomain.NativeFailure{}
	}
	n.starts++
	if n.starts != 1 {
		n.t.Fatal("duplicate child")
	}
	if n.unknownStart {
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	return n, nil
}

func (n *taskClaudeNative) Handle() string { return "controlled-child-" + n.operation }

func (n *taskClaudeNative) Read(_ context.Context, w processclient.Window) (*processsvc.Observation, error) {
	if w.StdoutOffset != n.offset || w.StderrOffset != 0 || n.reads >= len(n.frames) {
		n.t.Fatal("foreign or extra read", w, n.reads)
	}
	data := []byte(n.frames[n.reads])
	n.reads++
	n.offset += uint64(len(data))
	o := &processsvc.Observation{Handle: n.Handle(), Root: processdomain.RootRunning, GroupCleanup: processdomain.CleanupPending, DescendantCleanup: processdomain.CleanupPending, Stdout: data, StdoutOffset: w.StdoutOffset, StdoutNext: n.offset, StdoutBytes: n.offset}
	if n.reads == len(n.frames) {
		zero := 0
		o.Root = processdomain.RootExited
		o.Waited = true
		o.ExitCode = &zero
		o.OutputDrained = true
		o.GroupCleanup = processdomain.CleanupConfirmed
		o.DescendantCleanup = processdomain.CleanupConfirmed
		if n.unverifiedCleanup {
			o.DescendantCleanup = processdomain.CleanupUnverified
		}
	}
	return o, nil
}

func (n *taskClaudeNative) Cancel(context.Context) (*processclient.CancelReceipt, error) {
	n.t.Fatal("unqualified signal attempted")
	return nil, errors.New("unavailable")
}

type taskClaudeFixture struct {
	t                  *testing.T
	task               *taskRuntimeTestFixture
	clock              *computerClockFixture
	access             *taskClaudeAccess
	native             *taskClaudeNative
	inputs             taskfixture.TaskRuntimeInputs
	ingress            *taskfixture.TaskIngress
	outputs            []string
	qualificationCalls int
	qualificationError error
}

func taskClaudeSetup(t *testing.T) *taskClaudeFixture {
	t.Helper()
	f := &taskClaudeFixture{t: t, task: taskRuntimeTestNewFixture(t, task.Claude), clock: &computerClockFixture{now: time.UnixMilli(1900000000000)}, access: &taskClaudeAccess{Repository: accessrepo.New()}}
	f.selectInvocation("create-1", false)
	return f
}

func (f *taskClaudeFixture) selectInvocation(operation string, resume bool) {
	t := f.t
	b := f.task.route.Selection()
	identity := authority.Identity{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch}
	policy := authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "writer", Root: "/fixture/writer", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: f.clock.Now().Add(12 * time.Hour)}
	approval := authority.Approval{OwnerID: b.OwnerID, ComputerID: "computer", Generation: 1, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "writer", Root: "/fixture/writer", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "3"}, ShellVerified: true}}, Capabilities: policy.Capabilities, Commands: policy.Commands, Network: policy.Network, ExpiresAt: policy.ExpiresAt}
	grant, err := authority.Derive(approval, authority.Admission{Identity: identity, AuthorityID: "authority", ComputerID: "computer", ComputerGeneration: 1, Policy: policy}, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: b.ParticipantID, Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	f.access.PutApproval(approval)
	f.access.PutParticipant(*participant)
	peer, err := admissionpeer.NewTask(f.task.runtime.Admission())
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := execution.New(f.access, peer, f.clock, execution.Ceiling{Participant: *participant, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	message := "initial"
	final := taskClaudeFinal
	if resume {
		message = "followup"
		final = strings.Replace(taskClaudeFinal, "Retained Claude result", "Retained resumed result", 1)
	}
	f.native = &taskClaudeNative{t: t, operation: operation, message: message, resume: resume, scope: processclient.Scope{RuntimeID: "controlled-cli", WorkspaceID: "writer", Root: "/fixture/writer", Cwd: "/fixture/writer", RootIdentity: approval.Workspaces[0].RootIdentity}, frames: []string{taskClaudeInit + taskClaudeDelta, final}}
	q := claude.Selection{Binding: f.task.taskRuntimeTestAuthority.Binding, Scope: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}, RuntimeID: "controlled-cli", AdmissionID: "authority", SessionID: taskClaudeSession, ReportedModel: "selected-runtime-model", Efforts: []claude.EffortMapping{{Requested: "high", Argument: "high"}}, ExactResume: true}
	f.inputs = taskfixture.TaskRuntimeInputs{Route: f.task.route, Binding: q.Binding, Authority: f.task.taskRuntimeTestAuthority, Claude: &taskfixture.ClaudeTaskInputs{Selection: q, OperationID: operation, Process: &ClaudeProcessInputs{Issuer: issuer, Preparer: f.native, Reservations: f.native, Clock: f.clock, Recheck: func(_ context.Context, got claude.Selection) (task.Capabilities, error) {
		f.qualificationCalls++
		if !reflect.DeepEqual(got, q) {
			t.Fatal("qualification identity changed")
		}
		if f.qualificationError != nil {
			return task.Capabilities{}, f.qualificationError
		}
		return task.Capabilities{Create: true, Resume: true, Continue: true, Cancel: true}, nil
	}, Output: func(_ context.Context, ref task.Reference, s string) error {
		if ref.SessionID != taskClaudeSession || ref.InvocationID != operation {
			t.Fatal("uncorrelated output", ref)
		}
		f.outputs = append(f.outputs, s)
		return nil
	}}}}
	f.ingress, err = container.NewTaskIngress(f.inputs, controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTaskClaudeCommonWireDefersLeaseUntilAdmission(t *testing.T) {
	f := taskClaudeSetup(t)
	p := taskWireTestConnect(t, f.ingress)
	if f.qualificationCalls != 0 || f.access.calls != 0 {
		t.Fatal("constructor performed qualification/admission")
	}
	resolved := taskfixture.TaskWireTestData[wire.TaskResolution](t, p.Call("task.resolve", "", "{}"), "TaskResolution")
	if !resolved.Capabilities.Create || !resolved.Capabilities.Resume || resolved.Capabilities.Continue || resolved.Capabilities.Cancel || f.access.calls != 0 {
		t.Fatal("unavailable controls or early admission", resolved)
	}
	f.clock.now = f.clock.now.Add(time.Hour)
	admittedAt := f.clock.Now()
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	progress := taskfixture.TaskWireTestData[wire.TaskObservation](t, p.Call("task.observation.read", "", `{"dispatchId":"create-1","includeResult":true}`), "TaskObservation")
	if progress.Retained || progress.Lifecycle != "running" || len(progress.Events) != 1 || progress.Events[0].Kind != "provider_started" || !reflect.DeepEqual(f.outputs, []string{"Useful partial"}) || f.native.reads != 1 || !f.native.deadline.Equal(admittedAt.Add(authority.OrdinaryExecutionLifetime)) {
		t.Fatal("output or lease ordering", progress, f.outputs, f.native.deadline)
	}
	taskfixture.TaskWireTestData[wire.TaskStatus](t, p.Call("task.observe", "", "{}"), "TaskStatus")
	result := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !result.Retained || result.Text != "Retained Claude result" || result.Delivery != "not_observed" || result.Reference.SessionId == nil || *result.Reference.SessionId != taskClaudeSession {
		t.Fatal("provider report not retained", result)
	}
	// Re-reading after lease expiry serves durable Task state without reminting.
	calls, reads := f.access.calls, f.native.reads
	f.clock.now = f.clock.now.Add(time.Hour)
	again := taskfixture.TaskWireTestData[wire.TaskDispatch](t, p.Call("task.result", "", `{"dispatchId":"create-1"}`), "TaskDispatch")
	if !reflect.DeepEqual(again, result) || calls != f.access.calls || reads != f.native.reads || f.native.starts != 1 || f.native.reservations != 1 || f.native.prepares != 1 {
		t.Fatal("retained result re-executed")
	}
	frames, _ := json.Marshal(p.Frames)
	if strings.Contains(string(frames), "PRIVATE_REASONING") {
		t.Fatal("private reasoning disclosed")
	}
	t.Logf("TASK_WIRE_CONTROLLED_FRAMES %s", frames)
}

func TestTaskClaudeCommonWireUnknownNeverReconstructs(t *testing.T) {
	for _, mode := range []string{"lease", "reservation", "start", "cleanup", "revoke-before-spawn", "expiry-before-spawn"} {
		t.Run(mode, func(t *testing.T) {
			f := taskClaudeSetup(t)
			p := taskWireTestConnect(t, f.ingress)
			switch mode {
			case "lease":
				f.access.fail = true
			case "reservation":
				f.native.unknownReservation = true
			case "start":
				f.native.unknownStart = true
			case "cleanup":
				f.native.unverifiedCleanup = true
			case "revoke-before-spawn":
				f.native.beforeSpawn = func() { f.access.RevokeParticipant("participant") }
			case "expiry-before-spawn":
				f.native.beforeSpawn = func() { f.clock.now = f.clock.now.Add(authority.OrdinaryExecutionLifetime) }
			}
			r := p.Call("task.create", "create-1", `{"message":"initial"}`)
			if mode == "cleanup" {
				taskfixture.TaskWireTestData[wire.TaskMutation](t, r, "TaskMutation")
				r = p.Call("task.observe", "", "{}")
			}
			if r.Result == nil || r.Result.Status == "ok" {
				t.Fatal("fault became known", r)
			}
			prepares, reservations, starts, reads, access := f.native.prepares, f.native.reservations, f.native.starts, f.native.reads, f.access.calls
			f.access.fail = false
			f.clock.now = f.clock.now.Add(time.Hour)
			for _, id := range []string{"create-1", "replacement-2"} {
				r = p.Call("task.create", id, `{"message":"initial"}`)
				if mode == "cleanup" && id == "create-1" {
					// Start was acknowledged before the later observation failed.
					// Exact replay may return that historical receipt without effect.
					prior := taskfixture.TaskWireTestData[wire.TaskMutation](t, r, "TaskMutation")
					if prior.Receipt.State != "known" || prior.Receipt.Lifecycle == nil || *prior.Receipt.Lifecycle != "running" || prior.Receipt.Result != "" {
						t.Fatal("historical start became a terminal result", prior)
					}
				} else if r.Result == nil || r.Result.Status == "ok" {
					t.Fatal("unknown allowed a new effect", r)
				}
			}
			if f.native.prepares != prepares || f.native.reservations != reservations || f.native.starts != starts || f.native.reads != reads || f.access.calls != access {
				t.Fatal("fault selected another lease or process")
			}
			if (mode == "lease" || mode == "reservation" || mode == "revoke-before-spawn" || mode == "expiry-before-spawn") && f.native.starts != 0 {
				t.Fatal("refusal caused effect")
			}
		})
	}
}

func TestTaskClaudeMissingQualificationCannotReachComputer(t *testing.T) {
	for _, mode := range []string{"issuer", "preparer", "reservation", "clock", "qualifier", "qualification-refused", "revoked-after-admission"} {
		t.Run(mode, func(t *testing.T) {
			f := taskClaudeSetup(t)
			in := f.inputs
			selected := *claudeOf(in)
			process := *selected.Process.(*ClaudeProcessInputs)
			selected.Process, in.Claude = &process, &selected
			switch mode {
			case "issuer":
				process.Issuer = nil
			case "preparer":
				var missing *taskClaudeNative
				process.Preparer = missing
			case "reservation":
				var missing *taskClaudeNative
				process.Reservations = missing
			case "clock":
				var missing *computerClockFixture
				process.Clock = missing
			case "qualifier":
				process.Recheck = nil
			case "qualification-refused":
				f.qualificationError = task.ErrUnavailable
			case "revoked-after-admission":
				qualify := process.Recheck
				process.Recheck = func(ctx context.Context, q claude.Selection) (task.Capabilities, error) {
					f.task.journal.Mu.Lock()
					admitted := f.task.journal.Snapshot != nil
					f.task.journal.Mu.Unlock()
					if admitted {
						return task.Capabilities{}, task.ErrUnavailable
					}
					return qualify(ctx, q)
				}
			}
			ingress, err := container.NewTaskIngress(in, controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"})
			if mode == "qualification-refused" || mode == "revoked-after-admission" {
				if err != nil {
					t.Fatal("lazy composition qualified", err)
				}
				p := taskWireTestConnect(t, ingress)
				r := p.Call("task.create", "create-1", `{"message":"initial"}`)
				if r.Result == nil || r.Result.Status == "ok" {
					t.Fatal("missing qualification enabled dispatch", r)
				}
			} else if err == nil {
				t.Fatal("missing prerequisite constructed")
			}
			if f.access.calls != 0 || f.native.prepares != 0 || f.native.reservations != 0 || f.native.starts != 0 || f.native.reads != 0 {
				t.Fatal("qualification failure reached Computer")
			}
		})
	}
}

// ClaudeProcessInputs holds the composition's arguments as these tests vary
// them one at a time.
type ClaudeProcessInputs struct {
	Issuer       *execution.Service
	Preparer     processclient.InvocationPreparer
	Reservations processsvc.Reservation
	Clock        computerport.Clock
	Recheck      func(context.Context, claude.Selection) (task.Capabilities, error)
	Output       func(context.Context, task.Reference, string) error
}

func (h ClaudeProcessInputs) Provider(selected claude.Selection, operation string, route repo.SelectedJournal) (client.Provider, error) {
	return container.NewClaudeHost(h.Issuer, h.Preparer, h.Reservations, h.Clock, h.Recheck, h.Output).Provider(selected, operation, route)
}

// newTaskClaudeProvider builds the deferred provider over the operation's own
// native host. Its reservation is explicit, so no route is read.
func newTaskClaudeProvider(in *taskfixture.ClaudeTaskInputs) (*claude.Provider, error) {
	provider, err := in.Process.Provider(in.Selection, in.OperationID, nil)
	concrete, _ := provider.(*claude.Provider)
	return concrete, err
}

func taskClaudeDispatch(f *taskClaudeFixture) client.Dispatch {
	q := claudeOf(f.inputs).Selection
	return client.Dispatch{Message: "initial", Intent: task.Intent{OperationID: "create-1", TaskID: q.Scope.TaskID, Digest: "digest", Action: task.Create, Binding: q.Binding, Admission: q.Scope}}
}

func taskClaudeProgress(task.Reference) error { return nil }

func TestTaskClaudeProviderRefusesBeforeSelectingAHost(t *testing.T) {
	f := taskClaudeSetup(t)
	ctx := context.Background()
	p, err := newTaskClaudeProvider(claudeOf(f.inputs))
	if err != nil {
		t.Fatal(err)
	}
	other := claudeOf(f.inputs).Selection.Binding
	other.Model = "other"
	if _, err = p.Supports(ctx, other); !errors.Is(err, task.ErrIdentity) || f.qualificationCalls != 0 {
		t.Fatal("foreign binding qualified", err)
	}
	// Qualification never admits a shell, and no active control survives it.
	caps, err := p.Supports(ctx, claudeOf(f.inputs).Selection.Binding)
	if err != nil || caps != (task.Capabilities{Create: true, Resume: true}) || f.access.calls != 0 || f.qualificationCalls != 1 {
		t.Fatal("qualification admitted or widened", caps, err, f.access.calls)
	}
	if _, err = p.Observe(ctx, claudeOf(f.inputs).Selection.Binding, task.Reference{}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("observed without a host", err)
	}
	refused := func(code string, r task.Receipt, err error) {
		t.Helper()
		if err != nil || r != (task.Receipt{State: task.Rejected, Code: code}) {
			t.Fatal(r, err, "want", code)
		}
	}
	d := taskClaudeDispatch(f)
	r, err := p.Dispatch(ctx, d, nil)
	refused("CLAUDE_TASK_IDENTITY_MISMATCH", r, err)
	foreign := d
	foreign.Intent.OperationID = "other"
	r, err = p.Dispatch(ctx, foreign, taskClaudeProgress)
	refused("CLAUDE_TASK_IDENTITY_MISMATCH", r, err)
	empty := d
	empty.Message = " "
	r, err = p.Dispatch(ctx, empty, taskClaudeProgress)
	refused("CLAUDE_TASK_SELECTION_REFUSED", r, err)
	r, err = p.DispatchObserved(ctx, d, taskClaudeProgress, nil)
	refused("CLAUDE_TASK_INVALID", r, err)
	if f.access.calls != 0 || f.native.prepares != 0 || f.qualificationCalls != 1 {
		t.Fatal("refusal reached qualification or Computer", f.access.calls)
	}
}

// Dispatch marks itself attempted and pending, then releases its mutex for the
// lease and the host. Everything that arrives meanwhile is unknown at once.
func TestTaskClaudeProviderIsUnknownWhileItsHostIsSelected(t *testing.T) {
	f := taskClaudeSetup(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	in := *claudeOf(f.inputs)
	process := *in.Process.(*ClaudeProcessInputs)
	process.Recheck = func(context.Context, claude.Selection) (task.Capabilities, error) {
		calls++
		close(entered)
		<-release
		return task.Capabilities{}, task.ErrUnavailable
	}
	in.Process = &process
	p, err := newTaskClaudeProvider(&in)
	if err != nil {
		t.Fatal(err)
	}
	d := taskClaudeDispatch(f)
	type outcome struct {
		r   task.Receipt
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		r, err := p.Dispatch(ctx, d, taskClaudeProgress)
		done <- outcome{r, err}
	}()
	<-entered
	unknown := func(r task.Receipt, err error) {
		t.Helper()
		if !errors.Is(err, task.ErrUnknown) || r != (task.Receipt{State: task.Uncertain}) {
			t.Fatal("not unknown", r, err)
		}
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if _, err := p.Supports(ctx, d.Intent.Binding); !errors.Is(err, task.ErrUnknown) {
			t.Error("pending selection qualified", err)
		}
		if _, err := p.Observe(ctx, d.Intent.Binding, task.Reference{}); !errors.Is(err, task.ErrUnknown) {
			t.Error("pending selection observed", err)
		}
		if r, err := p.Dispatch(ctx, d, taskClaudeProgress); !errors.Is(err, task.ErrUnknown) || r.State != task.Uncertain {
			t.Error("pending selection dispatched", r, err)
		}
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("selection held the provider mutex")
	}
	close(release)
	first := <-done
	unknown(first.r, first.err)
	// The failure is sticky: no second selection, lease or host.
	unknown(p.Dispatch(ctx, d, taskClaudeProgress))
	if _, err := p.Supports(ctx, d.Intent.Binding); !errors.Is(err, task.ErrUnknown) || calls != 1 || f.access.calls != 0 {
		t.Fatal("failed selection was retried", err, calls)
	}
}

func TestTaskClaudeProviderKeepsPanicsUnknown(t *testing.T) {
	f := taskClaudeSetup(t)
	ctx := context.Background()
	in := *claudeOf(f.inputs)
	process := *in.Process.(*ClaudeProcessInputs)
	process.Recheck = func(context.Context, claude.Selection) (task.Capabilities, error) { panic("qualifier") }
	in.Process = &process
	p, err := newTaskClaudeProvider(&in)
	if err != nil {
		t.Fatal(err)
	}
	if caps, err := p.Supports(ctx, in.Selection.Binding); !errors.Is(err, task.ErrUnknown) || caps != (task.Capabilities{}) {
		t.Fatal(caps, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for _, c := range []context.Context{nil, canceled} {
		if _, err := p.Supports(c, in.Selection.Binding); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal("dead context qualified", err)
		}
	}
	// A dispatch whose qualification panics selects nothing and stays unknown.
	if r, err := p.Dispatch(ctx, taskClaudeDispatch(f), taskClaudeProgress); !errors.Is(err, task.ErrUnknown) || r.State != task.Uncertain || f.access.calls != 0 {
		t.Fatal(r, err)
	}
}

func TestTaskClaudeForeignAuthorityLeaseIsUnknownBeforePreparation(t *testing.T) {
	f := taskClaudeSetup(t)
	claudeOf(f.inputs).Selection.AdmissionID = "other-authority"
	claudeOf(f.inputs).Process.(*ClaudeProcessInputs).Recheck = func(context.Context, claude.Selection) (task.Capabilities, error) {
		return task.Capabilities{Create: true}, nil
	}
	ingress, err := container.NewTaskIngress(f.inputs, controlct.Parent{ThreadID: "parent", TurnID: "parent-turn"})
	if err != nil {
		t.Fatal(err)
	}
	r := taskWireTestConnect(t, ingress).Call("task.create", "create-1", `{"message":"initial"}`)
	if r.Result == nil || r.Result.Status == "ok" || f.access.calls == 0 || f.native.prepares != 0 || f.native.starts != 0 {
		t.Fatal("foreign lease prepared an invocation", r)
	}
}

// An absent native prerequisite keeps its public code, and a typed-nil
// reservation is an invalid choice, never replaced by the route's journal.
func TestTaskClaudeAbsentHostPrerequisiteKeepsItsCode(t *testing.T) {
	for _, mode := range []string{"issuer", "preparer", "reservation", "clock", "qualifier"} {
		t.Run(mode, func(t *testing.T) {
			f := taskClaudeSetup(t)
			in := f.inputs
			selected := *claudeOf(in)
			process := *selected.Process.(*ClaudeProcessInputs)
			selected.Process, in.Claude = &process, &selected
			switch mode {
			case "issuer":
				process.Issuer = nil
			case "preparer":
				process.Preparer = nil
			case "reservation":
				var missing *taskClaudeNative
				process.Reservations = missing
			case "clock":
				process.Clock = nil
			case "qualifier":
				process.Recheck = nil
			}
			r, err := container.NewTaskRuntime(in)
			if r != nil {
				t.Fatal("missing prerequisite composed a runtime")
			}
			runtimeFailure(t, err, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
		})
	}
}

// The route's reservation is chosen before the completeness check, and the
// completeness check precedes the selection's own parse.
func TestTaskClaudeHostRefusesInOrder(t *testing.T) {
	f := taskClaudeSetup(t)
	selected := claudeOf(f.inputs)
	complete := *selected.Process.(*ClaudeProcessInputs)
	without := func(edit func(*ClaudeProcessInputs)) ClaudeProcessInputs {
		out := complete
		edit(&out)
		return out
	}
	unparsed := selected.Selection
	unparsed.Efforts = nil
	route, routed := f.task.route, without(func(h *ClaudeProcessInputs) { h.Reservations = nil })
	for name, c := range map[string]struct {
		host      ClaudeProcessInputs
		selection claude.Selection
		operation string
		route     repo.SelectedJournal
		code      string
	}{
		"nothing":                 {ClaudeProcessInputs{}, unparsed, "", nil, "TASK_RUNTIME_RESERVATION_UNAVAILABLE"},
		"no route reservation":    {routed, selected.Selection, "create-1", nil, "TASK_RUNTIME_RESERVATION_UNAVAILABLE"},
		"route before the check":  {without(func(h *ClaudeProcessInputs) { h.Reservations, h.Issuer = nil, nil }), selected.Selection, "create-1", nil, "TASK_RUNTIME_RESERVATION_UNAVAILABLE"},
		"explicit needs no route": {without(func(h *ClaudeProcessInputs) { h.Issuer = nil }), selected.Selection, "create-1", nil, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE"},
		"check before the parse":  {without(func(h *ClaudeProcessInputs) { h.Preparer = nil }), unparsed, "", route, "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE"},
		"unparsed selection":      {complete, unparsed, "create-1", route, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		"unnamed operation":       {complete, selected.Selection, "", route, "TASK_RUNTIME_INPUT_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			provider, err := c.host.Provider(c.selection, c.operation, c.route)
			if provider != nil {
				t.Fatal("refused host composed a provider")
			}
			runtimeFailure(t, err, c.code)
		})
	}
	if provider, err := routed.Provider(selected.Selection, "create-1", route); err != nil || provider == nil {
		t.Fatal("the route's reservation was not selected", err)
	}
	if f.access.calls != 0 || f.qualificationCalls != 0 || f.native.prepares != 0 {
		t.Fatal("composition admitted or qualified")
	}
}

// The process contract opens over the lease the provider admitted: one operation
// reads current authority for its one admission and for the checks under that
// lease, never for a second admission.
func TestTaskClaudeOpensOverTheAdmittedLease(t *testing.T) {
	f := taskClaudeSetup(t)
	p := taskWireTestConnect(t, f.ingress)
	taskfixture.TaskWireTestData[wire.TaskMutation](t, p.Call("task.create", "create-1", `{"message":"initial"}`), "TaskMutation")
	if f.access.calls != 10 || f.native.starts != 1 {
		t.Fatal("admissions of one operation", f.access.calls)
	}
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*taskClaudeNative) MatchesPolicy(port.AccessSnapshot) bool { return true }
