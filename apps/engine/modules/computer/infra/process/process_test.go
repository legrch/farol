package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processcontract "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
)

// All tests inject the private OS boundary and manual timer. NONE invokes
// nativeBoundary.Start, exec/spawn, signals, a shell, a daemon or a provider.
type testClock struct{ value time.Time }

func (c *testClock) Now() time.Time { return c.value }

type waited struct {
	result exit
	err    error
}
type ownedDouble struct {
	mutex     sync.Mutex
	result    chan waited
	kills     int
	killError error
}

func (o *ownedDouble) Wait() (exit, error) { v := <-o.result; return v.result, v.err }
func (o *ownedDouble) Kill() error {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.kills++
	return o.killError
}
func (o *ownedDouble) killCount() int { o.mutex.Lock(); defer o.mutex.Unlock(); return o.kills }

type boundaryDouble struct {
	root           *ownedDouble
	calls          int
	captured       Command
	stdout, stderr io.Writer
	before         func()
	err            error
}

func (b *boundaryDouble) Start(ctx context.Context, c Command, check func(context.Context) error, out, diag io.Writer) (owned, error) {
	b.calls++
	b.captured = copyCommand(c)
	b.stdout, b.stderr = out, diag
	if b.before != nil {
		b.before()
	}
	if err := check(ctx); err != nil {
		return nil, &processdomain.NativeFailure{}
	}
	if b.err != nil {
		return nil, b.err
	}
	return b.root, nil
}

type manualTimer struct {
	mutex    sync.Mutex
	callback func()
	stopped  bool
	duration time.Duration
}

func (m *manualTimer) Stop() bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	old := m.stopped
	m.stopped = true
	return !old
}
func (m *manualTimer) fire() {
	m.mutex.Lock()
	if m.stopped {
		m.mutex.Unlock()
		return
	}
	f := m.callback
	m.mutex.Unlock()
	f()
}

type timers struct {
	mutex sync.Mutex
	all   []*manualTimer
}

func (t *timers) schedule(d time.Duration, f func()) timer {
	m := &manualTimer{callback: f, duration: d}
	t.mutex.Lock()
	t.all = append(t.all, m)
	t.mutex.Unlock()
	return m
}
func (t *timers) at(i int) *manualTimer { t.mutex.Lock(); defer t.mutex.Unlock(); return t.all[i] }
func fixture(t *testing.T) (*Prepared, *boundaryDouble, *testClock, *timers) {
	t.Helper()
	clock := &testClock{time.UnixMilli(1900000000000)}
	command := Command{WorkspaceID: "code", Root: "/approved/code", Cwd: "/approved/code", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, Executable: "/selected/command", ExecutableSHA256: strings.Repeat("a", 64), Args: []string{"arg"}, Environment: []string{"PATH=/usr/bin", "LANG=C.UTF-8"}, Input: []byte("input")}
	boundary := &boundaryDouble{root: &ownedDouble{result: make(chan waited, 1)}}
	timers := &timers{}
	p, err := newPrepared(command, boundary, clock, timers.schedule)
	if err != nil {
		t.Fatal(err)
	}
	return p, boundary, clock, timers
}
func spawn(t *testing.T, p *Prepared, c *testClock, check func(context.Context) error) *Child {
	t.Helper()
	out, err := p.Spawn(context.Background(), client.Spawn{Deadline: c.Now().Add(15 * time.Second), Check: check})
	if err != nil {
		t.Fatal(err)
	}
	return out.(*Child)
}
func finish(t *testing.T, c *Child, b *boundaryDouble, valid bool) {
	t.Helper()
	code := 0
	if valid {
		b.root.result <- waited{result: exit{Code: &code, Waited: true, Drained: true}}
	} else {
		b.root.result <- waited{err: errors.New("Wait unavailable")}
	}
	select {
	case <-c.done:
	case <-time.After(time.Second):
		t.Fatal("boundary Wait did not settle")
	}
}
func TestNativeOwningHandleSeparatesRootWaitAndCohort(t *testing.T) {
	p, b, c, _ := fixture(t)
	child := spawn(t, p, c, func(context.Context) error { return nil })
	finish(t, child, b, true)
	out, err := child.Read(context.Background(), client.Window{})
	if err != nil || !out.Waited || out.Root != processdomain.RootExited || out.ExitCode == nil || *out.ExitCode != 0 || out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
		t.Fatal(out, err)
	}
	receipt, err := child.Cancel(context.Background())
	if err != nil || receipt.Status != processdomain.CancelStatusAlreadyTerminal || b.root.killCount() != 0 {
		t.Fatal("reaped root did not retain a no-effect cancel acknowledgement")
	}
	if _, err := p.Spawn(context.Background(), client.Spawn{Deadline: c.Now().Add(time.Hour), Check: func(context.Context) error { return nil }}); err == nil || b.calls != 1 {
		t.Fatal("redispatch after Wait")
	}
}
func TestLostWaitCannotBecomeSignalOrTerminalProof(t *testing.T) {
	p, b, c, scheduled := fixture(t)
	child := spawn(t, p, c, func(context.Context) error { return nil })
	finish(t, child, b, false)
	scheduled.at(0).fire()
	receipt, err := child.Cancel(context.Background())
	if err != nil || receipt.Status != processdomain.CancelStatusUnknown || b.root.killCount() != 0 {
		t.Fatal("signal after unknown Wait")
	}
	out, err := child.Read(context.Background(), client.Window{})
	if err != nil || out.Waited || out.GroupCleanup != processdomain.CleanupUnverified {
		t.Fatal(out, err)
	}
}
func TestRefusedSignalHasNoEscalationOrAlternateAttempt(t *testing.T) {
	p, b, c, scheduled := fixture(t)
	b.root.killError = errors.New("EPERM double")
	child := spawn(t, p, c, func(context.Context) error { return nil })
	receipt, err := child.Cancel(context.Background())
	if err != nil || receipt.Status != processdomain.CancelStatusUnknown {
		t.Fatal(receipt, err)
	}
	scheduled.at(0).fire()
	scheduled.at(1).fire()
	child.Cancel(context.Background())
	if b.root.killCount() != 1 {
		t.Fatal("signal replay")
	}
	finish(t, child, b, true)
}
func TestFixedDeadlineAndOwnerRevocationRequestOnlyOneStop(t *testing.T) {
	for _, reason := range []string{"deadline", "owner"} {
		t.Run(reason, func(t *testing.T) {
			p, b, c, scheduled := fixture(t)
			admitted := true
			child := spawn(t, p, c, func(context.Context) error {
				if !admitted {
					return errors.New("owner unavailable")
				}
				return nil
			})
			if scheduled.at(0).duration != 15*time.Second {
				t.Fatal("deadline changed")
			}
			if reason == "deadline" {
				scheduled.at(0).fire()
			} else {
				admitted = false
				scheduled.at(1).fire()
			}
			child.Cancel(context.Background())
			if b.root.killCount() != 1 {
				t.Fatal("multiple stop effects")
			}
			out, err := child.Read(context.Background(), client.Window{})
			if err != nil || !out.CancelRequested || out.TimedOut != (reason == "deadline") || out.AuthorityLost != (reason == "owner") {
				t.Fatal(out, err)
			}
			finish(t, child, b, true)
		})
	}
}
func TestBoundedBinaryOutputAndIndependentWindows(t *testing.T) {
	p, b, c, _ := fixture(t)
	child := spawn(t, p, c, func(context.Context) error { return nil })
	payload := bytes.Repeat([]byte{0xff, 0, 0xe2}, 40000)
	if _, err := b.stdout.Write(payload); err != nil {
		t.Fatal(err)
	}
	b.stderr.Write([]byte{0, 0xff})
	first, err := child.Read(context.Background(), client.Window{})
	if err != nil || len(first.Stdout) != processdomain.WindowBytes || !bytes.Equal(first.Stdout, payload[:processdomain.WindowBytes]) || !bytes.Equal(first.Stderr, []byte{0, 0xff}) {
		t.Fatal("binary output/window changed", err)
	}
	first.Stdout[0] = 1
	next, err := child.Read(context.Background(), client.Window{StdoutOffset: first.StdoutNext, StderrOffset: 2})
	if err != nil || !bytes.Equal(next.Stdout, payload[processdomain.WindowBytes:]) || len(next.Stderr) != 0 {
		t.Fatal("bad next window", err)
	}
	b.stdout.Write(bytes.Repeat([]byte{'x'}, processdomain.MaximumOutput))
	limited, err := child.Read(context.Background(), client.Window{})
	if err != nil || limited.StdoutBytes+limited.StderrBytes != processdomain.MaximumOutput || !limited.OutputLimitReached || b.root.killCount() != 1 {
		t.Fatal("unbounded output or missing single stop")
	}
	finish(t, child, b, true)
}
func TestNativeAttemptFailureDoesNotReissueAndInputsAreCopied(t *testing.T) {
	p, b, c, _ := fixture(t)
	original := copyCommand(p.command)
	snapshot := copyCommand(original)
	sealed, err := newPrepared(original, b, c, p.schedule)
	if err != nil {
		t.Fatal(err)
	}
	p = sealed
	original.Args[0] = "changed"
	original.Environment[0] = "PATH=/changed"
	original.Input[0] = 'X'
	b.err = &processdomain.NativeFailure{Unknown: true}
	req := client.Spawn{Deadline: c.Now().Add(15 * time.Second), Check: func(context.Context) error { return nil }}
	if _, err := p.Spawn(context.Background(), req); err == nil {
		t.Fatal("lost ACK accepted")
	}
	if _, err := p.Spawn(context.Background(), req); err == nil || b.calls != 1 {
		t.Fatal("unknown start replay")
	}
	if b.captured.Args[0] != snapshot.Args[0] || b.captured.Environment[0] != snapshot.Environment[0] || !bytes.Equal(b.captured.Input, snapshot.Input) {
		t.Fatal("producer retained external mutable command")
	}
	command := copyCommand(p.command)
	command.Input[0] = 'X'
	command.Args[0] = "changed"
	command.Environment[0] = "PATH=/changed"
	if string(p.command.Input) != "input" || p.command.Args[0] != "arg" || p.command.Environment[0] != "PATH=/usr/bin" {
		t.Fatal("mutable command alias")
	}
}
func TestNoDefaultQualificationOrEnvironmentInheritance(t *testing.T) {
	p, _, c, _ := fixture(t)
	if _, err := New(p.command, nil, c); err == nil {
		t.Fatal("permissive default qualifier")
	}
	for _, environment := range [][]string{{"PATH=a", "PATH=b"}, {"INVALID"}, {"=value"}, {"TOKEN=x\x00y"}} {
		command := copyCommand(p.command)
		command.Environment = environment
		if validCommand(command) {
			t.Fatal("invalid environment accepted")
		}
	}
	command := copyCommand(p.command)
	command.Environment = []string{}
	copy := copyCommand(command)
	if copy.Environment == nil {
		t.Fatal("nil environment would inherit host state")
	}
}

func TestRefusalAtPreservesUnknownAndClosedNativeData(t *testing.T) {
	for _, tc := range []struct {
		in   *processdomain.NativeFailure
		want processdomain.NativeRefusalReason
	}{
		{&processdomain.NativeFailure{}, processdomain.RefusalDirectoryPolicy},
		{&processdomain.NativeFailure{Reason: processdomain.RefusalRuntimeIntegrity}, processdomain.RefusalRuntimeIntegrity},
		{&processdomain.NativeFailure{Reason: "/outside token=fixture"}, processdomain.RefusalUnclassified},
	} {
		var got *processdomain.NativeFailure
		if !errors.As(refusalAt(tc.in, processdomain.RefusalDirectoryPolicy), &got) || got.Reason != tc.want || got.Unknown {
			t.Fatal(got)
		}
	}
	for _, f := range []*processdomain.NativeFailure{{Unknown: true}, {Unknown: true, FilesystemUnsupported: true}} {
		if refusalAt(f, processdomain.RefusalDirectoryPolicy) != f {
			t.Fatal("unknown semantics replaced")
		}
	}
}

// CPU-only retained filesystem doubles. No native launch or owner workspace IO.
func TestLaunchMeasurementNativeRefusalReasons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason processdomain.NativeRefusalReason
	}{
		{"image", processdomain.RefusalExecutableIntegrity},
		{"root", processdomain.RefusalWorkspaceRootIdentity},
		{"cwd", processdomain.RefusalCwdFence},
		{"scratch", processdomain.RefusalDirectoryPolicy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, command, launch, fs := rootMeasurementFixture(t)
			switch tc.name {
			case "image":
				fs.executableError = launch.pins[0].Path
			case "root":
				fs.directoryError = command.Root
			case "cwd":
				command.Cwd = "/outside"
			case "scratch":
				fs.directoryError = launch.scratch
			}
			out, err := retainLaunchFiles(context.Background(), command, launch, fs)
			var got *processdomain.NativeFailure
			if out != nil || !errors.As(err, &got) || got.Reason != tc.reason || got.Unknown {
				t.Fatalf("wanted %s, got %#v", tc.reason, got)
			}
			fs.assertCloses(t, 1)
		})
	}
}

func TestWatchdogPreservesPreflightNativeReason(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	f.preparer.boundary.measure = func(context.Context, Command, *confinedLaunch) (launchMeasurement, error) {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalRuntimeIntegrity}
	}
	_, err := f.route.Start(context.Background(), processcontract.StartRequest{OperationID: "operation"})
	if err == nil || err.Error() != "PROCESS_NATIVE_REFUSED" {
		t.Fatal(err)
	}
	// Public contract is independently mapped and cannot disclose a native message.
	var failure *processcontract.Failure
	if !errors.As(err, &failure) || failure.NativeRefusalReason != "runtime_integrity" || failure.Retry != "never" || f.host.calls.Load() != 0 {
		t.Fatalf("preflight reason lost: %#v", failure)
	}
}

func TestWatchdogKeepsGenericPreflightRefusalCode(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	f.preparer.boundary.measure = func(context.Context, Command, *confinedLaunch) (launchMeasurement, error) {
		return nil, &processdomain.NativeFailure{FilesystemUnsupported: true}
	}
	_, err := f.route.Start(context.Background(), processcontract.StartRequest{OperationID: "operation"})
	var failure *processcontract.Failure
	if !errors.As(err, &failure) || failure.Code != "PROCESS_NATIVE_REFUSED" || failure.NativeRefusalReason != "filesystem_policy" || failure.Retry != "never" || f.host.calls.Load() != 0 {
		t.Fatalf("preflight public semantics changed: %#v", failure)
	}
}

// Pure value/measurement doubles only. No filesystem, process, shell,
// qualification, timer, admission, app, profile or provider is exercised.
func observationSelection() client.ObservedWorkspace {
	return client.ObservedWorkspace{WorkspaceID: "code", Root: "/workspace/code", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}
}

func TestWorkspaceObservationPureFixedSelectionAndEveryCall(t *testing.T) {
	selected := observationSelection()
	original := selected
	calls := 0
	w, err := newObservationWorkspace(selected, func(_ context.Context, root port.Root) (port.Root, error) {
		calls++
		if root != (port.Root{Path: original.Root, Device: "1", Inode: "2"}) {
			t.Fatal("measurement selected replacement values", root)
		}
		return root, nil
	})
	if err != nil || calls != 0 {
		t.Fatal("construction observed the host", err)
	}
	selected.Root = "/replacement"
	selected.RootIdentity.Inode = "3"
	for i := 0; i < 3; i++ {
		out, err := w.ObserveWorkspace(context.Background())
		if err != nil || out == nil || *out != original || calls != i+1 {
			t.Fatal("observation was cached or rebound", out, err)
		}
		out.WorkspaceID = "replacement"
		out.RootIdentity.Inode = "4"
	}
	if w.selected != original {
		t.Fatal("returned value aliased original selection")
	}
}

func TestWorkspaceObservationPureBoundaryFailuresRefuseWithoutRetry(t *testing.T) {
	for _, mode := range []string{"error", "empty", "path", "device", "inode", "cancel-during"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			w, err := newObservationWorkspace(observationSelection(), func(_ context.Context, root port.Root) (port.Root, error) {
				calls++
				switch mode {
				case "error":
					return port.Root{}, errors.New("private native detail /private/root")
				case "empty":
					return port.Root{}, nil
				case "path":
					root.Path = "/replacement"
				case "device":
					root.Device = "3"
				case "inode":
					root.Inode = "3"
				case "cancel-during":
					cancel()
				}
				return root, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := w.ObserveWorkspace(ctx)
			var failure *processdomain.NativeFailure
			if out != nil || !errors.As(err, &failure) || failure.Unknown || err.Error() != "PROCESS_NATIVE_UNAVAILABLE" || calls != 1 {
				t.Fatal("bad measurement accepted/leaked/retried", out, err, calls)
			}
		})
	}
}

func TestWorkspaceObservationPureInvalidInputAndCancelledBeforeMeasure(t *testing.T) {
	for _, change := range []func(*client.ObservedWorkspace){
		func(s *client.ObservedWorkspace) { s.WorkspaceID = "" },
		func(s *client.ObservedWorkspace) { s.WorkspaceID = "body/path" },
		func(s *client.ObservedWorkspace) { s.Root = "/" },
		func(s *client.ObservedWorkspace) { s.Root = "relative" },
		func(s *client.ObservedWorkspace) { s.Root = "/workspace/../other" },
		func(s *client.ObservedWorkspace) { s.RootIdentity.Device = "" },
		func(s *client.ObservedWorkspace) { s.RootIdentity.Device = "01" },
		func(s *client.ObservedWorkspace) { s.RootIdentity.Inode = "-1" },
		func(s *client.ObservedWorkspace) { s.RootIdentity.Inode = "18446744073709551616" },
	} {
		selected := observationSelection()
		change(&selected)
		calls := 0
		w, err := newObservationWorkspace(selected, func(_ context.Context, root port.Root) (port.Root, error) { calls++; return root, nil })
		if w != nil || err == nil || calls != 0 {
			t.Fatal("invalid original selection accepted", selected, err)
		}
	}
	if w, err := newObservationWorkspace(observationSelection(), nil); w != nil || err == nil {
		t.Fatal("missing boundary accepted")
	}
	calls := 0
	w, err := newObservationWorkspace(observationSelection(), func(_ context.Context, root port.Root) (port.Root, error) { calls++; return root, nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, ctx} {
		if out, err := w.ObserveWorkspace(ctx); out != nil || err == nil || calls != 0 {
			t.Fatal("cancelled/absent context measured workspace", out, err)
		}
	}
	var absent *WorkspaceObservation
	if out, err := absent.ObserveWorkspace(context.Background()); out != nil || err == nil {
		t.Fatal("nil producer observed")
	}
}

func TestWorkspaceObservationPurePublicAPIHasNoExecutionOrPathSelector(t *testing.T) {
	shape := reflect.TypeOf((*WorkspaceObservation)(nil))
	if shape.NumMethod() != 1 || shape.Method(0).Name != "ObserveWorkspace" || shape.Method(0).Type.NumIn() != 2 {
		t.Fatal("producer exposes request path, admission or execution controls")
	}
	for _, field := range []string{"lease", "deadline", "clock", "process", "command", "policy", "qualification"} {
		if _, ok := shape.Elem().FieldByName(field); ok {
			t.Fatal("producer retains execution/policy state", field)
		}
	}
}

// Only value construction/digest mapping. Neither nativeBoundary.Start nor
// Qualification is invoked. No CLI, filesystem, signals or provider effects.
type qualificationDouble struct{ calls int }

func (q *qualificationDouble) Qualify(context.Context, Command) error { q.calls++; return nil }
func nativePreparerFixture(t *testing.T) (*Preparer, Command, *qualificationDouble, processdomain.Invocation) {
	t.Helper()
	p, _, c, _ := fixture(t)
	template := copyCommand(p.command)
	template.Args = nil
	template.Input = nil
	qualifier := &qualificationDouble{}
	builder, err := NewPreparer("cli", template, qualifier, c)
	if err != nil {
		t.Fatal(err)
	}
	invocation := processdomain.Invocation{RuntimeID: "cli", SessionID: "exact-session", ModelID: "selected-model", AdmissionID: "authority", Arguments: []string{"--session-id", "exact-session", "--model", "selected-model"}, Input: []byte("synthetic input")}
	return builder, template, qualifier, invocation
}
func TestInvocationProducerMapsExactSelectedCommandAndCopies(t *testing.T) {
	builder, template, q, invocation := nativePreparerFixture(t)
	template.Environment[0] = "changed"
	selected, err := builder.Prepare(context.Background(), invocation)
	if err != nil {
		t.Fatal(err)
	}
	p := selected.(*Prepared)
	if p.command.Executable != "/selected/command" || p.command.Environment[0] != "PATH=/usr/bin" || p.command.Args[1] != "exact-session" || string(p.command.Input) != "synthetic input" || p.command.Binding.ModelID != "selected-model" || p.command.Binding.AdmissionID != "authority" || q.calls != 0 || p.attempted {
		t.Fatal("construction drift/dispatch")
	}
	digest := p.Seal().Digest
	invocation.Arguments[1] = "changed"
	invocation.Input[0] = 'X'
	observed := p.Invocation()
	observed.Arguments[1] = "changed"
	observed.Input[0] = 'Y'
	observed.SessionID = "changed"
	if p.Invocation().Arguments[1] != "exact-session" || string(p.Invocation().Input) != "synthetic input" || p.Invocation().SessionID != "exact-session" || p.Seal().Digest != digest {
		t.Fatal("mutable aliases changed selected command")
	}
	copy := copyCommand(p.command)
	copy.Binding.ModelID = "changed"
	if p.command.Binding.ModelID != "selected-model" {
		t.Fatal("binding alias")
	}
}
func TestInvocationProducerDigestBindsEverySelectedField(t *testing.T) {
	builder, _, _, original := nativePreparerFixture(t)
	base, err := builder.Prepare(context.Background(), original)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*processdomain.Invocation){func(v *processdomain.Invocation) { v.Arguments[0] = "changed" }, func(v *processdomain.Invocation) { v.Input[0] = 'X' }, func(v *processdomain.Invocation) { v.SessionID = "other-session" }, func(v *processdomain.Invocation) { v.ModelID = "other-model" }, func(v *processdomain.Invocation) { v.AdmissionID = "other-admission" }} {
		modified := original.Clone()
		change(&modified)
		next, err := builder.Prepare(context.Background(), modified)
		if err != nil || next.Seal().Digest == base.Seal().Digest {
			t.Fatal("digest did not bind selection", err)
		}
	}
}
func TestInvocationProducerRequiresTrustedTemplateAndQualification(t *testing.T) {
	builder, template, q, invocation := nativePreparerFixture(t)
	for _, change := range []func(*Command){func(c *Command) { c.Args = []string{"silently-prepend"} }, func(c *Command) { c.Input = []byte("silently-prepend") }, func(c *Command) { c.Binding = &InvocationBinding{RuntimeID: "another"} }, func(c *Command) { c.ExecutableSHA256 = "invalid" }, func(c *Command) { c.Environment = []string{"HOME=one", "HOME=two"} }} {
		bad := copyCommand(template)
		change(&bad)
		if _, err := NewPreparer("cli", bad, q, builder.clock); err == nil {
			t.Fatal("untrusted template accepted")
		}
	}
	if _, err := NewPreparer("cli", template, nil, builder.clock); err == nil {
		t.Fatal("unqualified default")
	}
	invocation.RuntimeID = "other"
	if _, err := builder.Prepare(context.Background(), invocation); err == nil {
		t.Fatal("runtime rebind")
	}
	invocation.RuntimeID = "cli"
	invocation.AdmissionID = "invalid admission"
	if _, err := builder.Prepare(context.Background(), invocation); err == nil {
		t.Fatal("invalid binding")
	}
	if q.calls != 0 {
		t.Fatal("construction qualified native effects")
	}
}
func TestInvocationProducerPreservesLegacyCommandEncoding(t *testing.T) {
	p, _, _, _ := fixture(t)
	encoded, err := json.Marshal(p.command)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"Binding"`) {
		t.Fatal("legacy fingerprint gained absent binding")
	}
}

func TestWorkspaceScriptBudget(t *testing.T) {
	s, command := rootScopedFixture(t)
	s.HostRuntime = &HostRuntimePlan{&hostRuntimeSnapshot{Assurance: InstalledHostRuntimeAssurance}}
	var paths []string
	for i := range 96 {
		paths = append(paths, fmt.Sprintf("/tools/developer/installations/version-%03d/bin", i))
	}
	for _, path := range []string{"/bin", strings.Join(paths, ":")} {
		s.Login.Path = path
		command.Environment = seatbeltEnvironment(s, true)
		if !slices.Contains(command.Environment, "PATH="+path) {
			t.Fatal("the test did not preserve the developer PATH")
		}
		command.Args = []string{"--noprofile", "--norc", "-c", strings.Repeat("x", commandTextBytes)}
		inv := processdomain.Invocation{RuntimeID: "cli", SessionID: "session", ModelID: "chatgpt", AdmissionID: "authority", Arguments: command.Args}
		if !inv.Valid() || !validCommand(command) {
			t.Fatal("producer overhead consumed command budget")
		}
		command.Args[3] += "x"
		if inv.Valid() || validCommand(command) {
			t.Fatal("accepted oversized script")
		}
		command.Args[3] = "true"
		command.Environment = []string{"PATH=" + strings.Repeat("x", watchdogVariableBytes)}
		if validCommand(command) {
			t.Fatal("accepted oversized environment")
		}
	}
}
