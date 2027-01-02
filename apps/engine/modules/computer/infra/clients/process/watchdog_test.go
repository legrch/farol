package process

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// CPU only: injected image/physical measurement, evidence, socket and owning
// helper Wait. No os/exec, actual watchdog, shell, sandbox, native signal or endpoint.
type watchdogTestProcess struct {
	ended   chan error
	waiting chan struct{}
	waits   atomic.Int32
}

func (p *watchdogTestProcess) Wait() error {
	p.waits.Add(1)
	if p.waiting != nil {
		close(p.waiting)
	}
	return <-p.ended
}

type watchdogTestHost struct {
	preflights     atomic.Int32
	calls          atomic.Int32
	starts         atomic.Int32
	stops          atomic.Int32
	process        *watchdogTestProcess
	peer           net.Conn
	frames         chan map[string]any
	engine         ExecutablePin
	beforeStart    func()
	beforePrepared func()
	beforeStop     func()
	holdWait       bool
	reply          string
	reservation    *watchdogReservation
	lease          *watchdogLease
}

func (h *watchdogTestHost) Start(ctx context.Context, engine ExecutablePin, cwd string, check func() error) (watchdogProcess, watchdogChannel, error) {
	h.preflights.Add(1)
	if h.beforeStart != nil {
		h.beforeStart()
	}
	return startWatchdogHelper(ctx, check, func() (watchdogProcess, watchdogChannel, error) {
		return h.start(engine, cwd)
	})
}

func (h *watchdogTestHost) start(engine ExecutablePin, cwd string) (watchdogProcess, watchdogChannel, error) {
	if h.lease.inspecting.Load() || h.reservation.calls != 1 {
		panic("helper before reservation/outside owner gate")
	}
	if cwd != "/approved/work/project" {
		panic("cwd drift")
	}
	h.calls.Add(1)
	h.engine = engine
	near, peer := net.Pipe()
	h.peer = peer
	go func() {
		defer peer.Close()
		defer func() {
			if !h.holdWait {
				h.process.ended <- nil
			}
		}()
		reader := bufio.NewReader(peer)
		for {
			raw, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			var message map[string]any
			if json.Unmarshal(raw, &message) != nil {
				return
			}
			h.frames <- message
			id := message["id"]
			var response any
			switch message["type"] {
			case "prepare":
				if h.beforePrepared != nil {
					h.beforePrepared()
				}
				if h.reply == "lost-prepared" {
					return
				}
				response = map[string]any{
					"type": "prepared",
					"id":   id,
				}
			case "start":
				h.starts.Add(1)
				if h.reply == "stall" {
					continue
				}
				if h.reply == "lost" {
					return
				}
				if h.reply == "malformed" {
					peer.Write([]byte("{\"type\":\"ready\",\"id\":false}\n"))
					return
				}
				response = map[string]any{
					"type": "ready",
					"id":   id,
				}
			case "stop":
				h.stops.Add(1)
				if h.beforeStop != nil {
					h.beforeStop()
				}
				if h.reply == "lost-stop" {
					return
				}
				if h.reply == "refused-stop" {
					response = map[string]any{
						"type": "signal-refused",
						"id":   id,
					}
					break
				}
				response = map[string]any{
					"type": "stop-requested",
					"id":   id,
				}
			default:
				return
			}
			raw, _ = json.Marshal(response)
			if _, err := peer.Write(append(raw, '\n')); err != nil {
				return
			}
		}
	}()
	if h.reply == "start-error" {
		return h.process, near, errors.New("synthetic possible helper start")
	}
	return h.process, near, nil
}

type watchdogFixture struct {
	preparer     *SupervisedPreparer
	route        capabilityport.Process
	seal         process.Seal
	lease        *watchdogLease
	reservation  *watchdogReservation
	clock        *watchdogClock
	host         *watchdogTestHost
	evidence     *confinementEvidenceDouble
	timers       *timers
	measurements atomic.Int32
}

func newWatchdogFixture(t *testing.T) *watchdogFixture {
	t.Helper()
	_, selection, command, evidence := confinementFixture(t)
	return newWatchdogFixtureFor(t, selection, command, evidence)
}

func newWatchdogFixtureFor(t *testing.T, selection SeatbeltSelection, command Command, evidence *confinementEvidenceDouble) *watchdogFixture {
	t.Helper()
	now := &watchdogClock{now: time.Now()}
	binding := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 7,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
	selection.Snapshot.Participant.Grant.Identity = binding.Identity
	selection.Snapshot.Participant.Grant.ExpiresAt = now.Now().Add(time.Hour)
	selection.Snapshot.Approval.ExpiresAt = now.Now().Add(time.Hour)
	policy, err := NewSeatbelt(selection, evidence)
	if err != nil {
		t.Fatal(err)
	}
	command.Args = nil
	command.Input = nil
	command.Binding = nil
	lease := &watchdogLease{
		binding:  binding,
		deadline: now.Now().Add(15 * time.Second),
		snapshot: selection.Snapshot,
	}
	reservation := &watchdogReservation{lease: lease}
	engine := ExecutablePin{"/selected/farol-backend", strings.Repeat("c", 64)}
	execution, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	preparer, err := NewSupervisedPreparer("cli", command, policy, engine, execution, now)
	if err != nil {
		t.Fatal(err)
	}
	host := &watchdogTestHost{
		process:     &watchdogTestProcess{ended: make(chan error, 1)},
		frames:      make(chan map[string]any, 8),
		reservation: reservation,
		lease:       lease,
	}
	f := &watchdogFixture{
		preparer:    preparer,
		lease:       lease,
		reservation: reservation,
		clock:       now,
		host:        host,
		evidence:    evidence,
		timers:      &timers{},
	}
	preparer.boundary.host = host
	preparer.boundary.measure = func(_ context.Context, original Command, launch *confinedLaunch) (launchMeasurement, error) {
		if lease.inspecting.Load() || reservation.calls != 1 {
			panic("measurement before reservation/under owner gate")
		}
		if original.Executable == launch.command.Executable || launch.command.Executable != seatbeltExecutable {
			panic("unconfined launch")
		}
		f.measurements.Add(1)
		return &watchdogMeasurementDouble{}, nil
	}
	t.Cleanup(func() {
		if host.peer != nil {
			host.peer.Close()
		}
	})
	return f
}
func (f *watchdogFixture) prepare(t *testing.T) {
	t.Helper()
	f.prepareWith(t, sampleInvocation())
}

// prepareWith prepares invocation and, the first time, builds the one command over
// the prepared launch.
func (f *watchdogFixture) prepareWith(t *testing.T, invocation process.Invocation) {
	t.Helper()
	prepared, err := f.preparer.Prepare(context.Background(), invocation)
	if err != nil || prepared == nil {
		t.Fatal(prepared, err)
	}
	if f.route == nil {
		f.seal = prepared.Seal()
		f.route, err = f.engine().Open(capabilityport.ProcessStart{
			OperationID:  "operation",
			Scope:        f.scope(),
			Lease:        f.lease,
			Prepared:     prepared,
			Reservations: f.reservation,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	f.preparer.selected.schedule = f.timers.schedule
}
func (f *watchdogFixture) start(t *testing.T) string {
	t.Helper()
	out, err := f.route.Dispatch(context.Background())
	if err != nil || out == "" {
		t.Fatal(out, err)
	}
	return out
}

// engine is the engine of the one command.
func (f *watchdogFixture) engine() capabilityport.ProcessEngine {
	return processcap.New(processcap.Deps{
		Gate:  computerfixture.Gate(func() gate.Gate { return &sync.Mutex{} }),
		Clock: computerfixture.Clock(func() clock.Clock { return f.clock }),
	})
}

// scope is the provenance of the one command, on the computer of its snapshot.
func (f *watchdogFixture) scope() process.ConnectorScope {
	grant := f.lease.snapshot.Participant.Grant
	return process.ConnectorScope{
		ConnectionID: "configured",
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("b", 64),
			ConnectorGeneration: 2,
		},
		OwnerID:            f.lease.binding.OwnerID,
		ComputerID:         grant.ComputerID,
		CallID:             "call",
		ComputerGeneration: grant.ComputerGeneration,
		Generation:         1,
	}
}

// read reads the live child under the command's own lease.
func (f *watchdogFixture) read(handle string) (*process.Reading, error) {
	reader := watchdogReader{f}
	return f.route.Read(context.Background(), capabilityport.ProcessReadParams{
		Reader:    reader,
		Workspace: reader,
		Handle:    handle,
		Window:    process.Window{},
	})
}

// watchdogReader is the command's own lease with READ added to what it allows.
// Its workspace observation is the root the preparation sealed: no physical
// root is looked at.
type watchdogReader struct {
	f *watchdogFixture
}

func (r watchdogReader) Binding() authority.Binding {
	return r.f.lease.Binding()
}
func (r watchdogReader) Deadline() time.Time {
	return r.f.lease.Deadline()
}
func (r watchdogReader) ConnectorScope() process.ReadScope {
	s := r.f.scope()
	return process.ReadScope{
		ConnectionID:       s.ConnectionID,
		Host:               s.Host,
		OwnerID:            s.OwnerID,
		ComputerID:         s.ComputerID,
		ComputerGeneration: s.ComputerGeneration,
	}
}
func (r watchdogReader) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	return r.f.lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect: func(snapshot authority.Snapshot) error {
			if snapshot.Participant == nil || snapshot.Approval == nil {
				return inspect(snapshot)
			}
			p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
			p.Grant.Capabilities = append(p.Grant.Capabilities, authority.Read)
			a.Capabilities = append(a.Capabilities, authority.Read)
			return inspect(authority.Snapshot{
				Participant: &p,
				Approval:    &a,
			})
		},
	})
}
func (r watchdogReader) ObserveWorkspace(context.Context) (*clientport.ObservedWorkspace, error) {
	return &clientport.ObservedWorkspace{
		WorkspaceID:  r.f.seal.WorkspaceID,
		Root:         r.f.seal.Root,
		RootIdentity: r.f.seal.RootIdentity,
	}, nil
}

func (f *watchdogFixture) child() *Child {
	f.preparer.selected.mutex.Lock()
	defer f.preparer.selected.mutex.Unlock()
	return f.preparer.selected.retained
}
func (f *watchdogFixture) emit(t *testing.T, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.host.peer.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
}
func (f *watchdogFixture) settle(t *testing.T) {
	t.Helper()
	f.host.peer.Close()
	select {
	case <-f.child().done:
	case <-time.After(time.Second):
		t.Fatal("CPU helper wait did not settle")
	}
	if f.host.process.waits.Load() != 1 {
		t.Fatal("helper Wait count")
	}
}
func TestWatchdogServiceRetainsUsefulForkingRootFactsWithoutTerminal(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	if f.host.calls.Load() != 0 || f.evidence.calls != 0 || f.reservation.calls != 0 {
		t.Fatal("preparation effects")
	}
	start := f.start(t)
	prepare, release := <-f.host.frames, <-f.host.frames
	if prepare["type"] != "prepare" || prepare["executable"] != seatbeltExecutable || prepare["deadlineAt"] != float64(f.lease.deadline.UnixMilli()) || release["type"] != "start" || f.evidence.calls != 2 {
		t.Fatal("launch/qualification/lease drift", prepare, release)
	}
	env := prepare["environment"].(map[string]any)
	if env["HOME"] == nil || env["NODE_OPTIONS"] != nil || f.host.engine.Path != "/selected/farol-backend" {
		t.Fatal("environment/image drift")
	}
	id := prepare["id"]
	f.emit(t, map[string]any{
		"type": "stdout",
		"id":   id,
		"data": "QQ==",
	})
	f.emit(t, map[string]any{
		"type": "stderr",
		"id":   id,
		"data": "RQ==",
	})
	f.emit(t, map[string]any{
		"type":   "close",
		"id":     id,
		"code":   7,
		"signal": nil,
	})
	f.settle(t)
	out, err := f.read(start)
	if err != nil || out.State != process.Unknown || out.Observation.Root != process.RootExited || !out.Observation.Waited || !out.Observation.OutputDrained || out.Observation.ExitCode == nil || *out.Observation.ExitCode != 7 || string(out.Observation.Stdout) != "A" || string(out.Observation.Stderr) != "E" || out.Observation.GroupCleanup != process.CleanupUnverified || out.Observation.DescendantCleanup != process.CleanupUnverified {
		t.Fatal(out, err)
	}
	if f.preparer.RetainedHandle() != start {
		t.Fatal("retained handle lost")
	}
	_, err = f.route.Dispatch(context.Background())
	if err == nil || f.host.calls.Load() != 1 || f.host.starts.Load() != 1 || f.reservation.calls != 1 {
		t.Fatal("unknown reissued")
	}
}
func TestWatchdogRefusesCurrentLossBeforeHelperAndBeforeRelease(t *testing.T) {
	for _, phase := range []string{"measure", "prepared", "expired"} {
		t.Run(phase, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.prepare(t)
			revoke := func() {
				f.lease.change(func(s *authority.Snapshot) { s.Participant.Grant.Commands = authority.NoCommands })
			}
			if phase == "measure" {
				original := f.preparer.boundary.measure
				f.preparer.boundary.measure = func(c context.Context, cmd Command, l *confinedLaunch) (launchMeasurement, error) {
					close, err := original(c, cmd, l)
					revoke()
					return close, err
				}
			}
			if phase == "prepared" {
				f.host.beforePrepared = revoke
			}
			if phase == "expired" {
				f.host.beforePrepared = func() { f.clock.advance(15 * time.Second) }
			}
			_, err := f.route.Dispatch(context.Background())
			if err == nil || f.host.starts.Load() != 0 {
				t.Fatal("dispatch under stale authority", err)
			}
			if phase == "measure" && f.host.calls.Load() != 0 {
				t.Fatal("helper before current check")
			}
			if f.host.calls.Load() != 0 {
				f.settle(t)
				if f.preparer.RetainedHandle() == "" {
					t.Fatal("possible helper lost")
				}
			}
		})
	}
}

func TestWatchdogRefusesOwnerLossDuringHelperPreflight(t *testing.T) {
	for _, phase := range []string{"revoked", "expired", "response-cancelled"} {
		t.Run(phase, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.prepare(t)
			response, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.host.beforeStart = func() {
				switch phase {
				case "revoked":
					f.lease.change(func(s *authority.Snapshot) { s.Participant.Grant.Commands = authority.NoCommands })
				case "expired":
					f.clock.advance(15 * time.Second)
				case "response-cancelled":
					cancel()
				}
			}
			_, err := f.route.Dispatch(response)
			if f.host.calls.Load() != 0 {
				f.settle(t)
			}
			if err == nil || f.host.preflights.Load() != 1 || f.host.calls.Load() != 0 || f.host.starts.Load() != 0 || f.preparer.RetainedHandle() != "" {
				t.Fatal("helper launched after owner loss during preflight", err, f.host.calls.Load())
			}
			_, err = f.route.Dispatch(context.Background())
			if err == nil || f.host.preflights.Load() != 1 || f.reservation.calls != 1 {
				t.Fatal("refused helper attempt repeated", err)
			}
		})
	}
}

func TestWatchdogFencePublishesUnknownBeforeHelperWait(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		root  string
		fault string
	}{
		{"running-lost-ipc", "", "disconnect"},
		{"running-malformed-ipc", "", "malformed"},
		{"running-signal-refused", "", "signal-refused"},
		{"running-output-limit", "", "output-limit"},
		{"exited-open-pipes", "exit", "signal-refused"},
		{"closed-root", "close", "signal-refused"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.host.holdWait = true
			f.host.process.waiting = make(chan struct{})
			f.prepare(t)
			start := f.start(t)
			child := f.child()
			child.mutex.Lock()
			watchdog := child.process.(*watchdogChild)
			child.mutex.Unlock()
			t.Cleanup(func() {
				f.host.peer.Close()
				f.host.process.ended <- nil
				select {
				case <-child.done:
				case <-time.After(time.Second):
					t.Error("released CPU helper Wait did not settle")
				}
			})
			select {
			case <-f.host.process.waiting:
			case <-time.After(time.Second):
				t.Fatal("CPU helper Wait did not start")
			}
			prepare := <-f.host.frames
			id := prepare["id"]
			f.emit(t, map[string]any{
				"type": "stdout",
				"id":   id,
				"data": "QQ==",
			})
			f.emit(t, map[string]any{
				"type": "stderr",
				"id":   id,
				"data": "RQ==",
			})
			if scenario.root != "" {
				f.emit(t, map[string]any{
					"type":   scenario.root,
					"id":     id,
					"code":   7,
					"signal": nil,
				})
			}
			switch scenario.fault {
			case "disconnect":
				f.host.peer.Close()
			case "malformed":
				f.emit(t, map[string]any{
					"type": "stdout",
					"id":   id,
					"data": "invalid",
				})
			default:
				f.emit(t, map[string]any{
					"type": scenario.fault,
					"id":   id,
				})
			}
			select {
			case <-watchdog.done:
			case <-time.After(time.Second):
				t.Fatal("CPU IPC did not fence")
			}
			select {
			case <-child.done:
				t.Fatal("IPC fence settled the unresolved helper Wait")
			default:
			}
			out, err := f.read(start)
			if err != nil || out.State != process.Unknown || out.Observation.GroupCleanup != process.CleanupUnverified || out.Observation.DescendantCleanup != process.CleanupUnverified {
				t.Fatal("IPC uncertainty hidden behind helper Wait", out, err)
			}
			if string(out.Observation.Stdout) != "A" || string(out.Observation.Stderr) != "E" || out.Observation.StdoutBytes != 1 || out.Observation.StderrBytes != 1 || out.Observation.OutputLimitReached != (scenario.fault == "output-limit") || out.Observation.OutputDrained != (scenario.root == "close") {
				t.Fatal("fence changed known output facts", out)
			}
			if scenario.root == "" {
				if out.Observation.Root != process.RootRunning || out.Observation.Waited || out.Observation.ExitCode != nil || out.Observation.ExitSignal != 0 {
					t.Fatal("fence fabricated root exit", out)
				}
			} else if out.Observation.Root != process.RootExited || !out.Observation.Waited || out.Observation.ExitCode == nil || *out.Observation.ExitCode != 7 || out.Observation.ExitSignal != 0 {
				t.Fatal("fence erased known root exit", out)
			}
			if _, err := f.route.Dispatch(context.Background()); err == nil {
				t.Fatal("fenced operation accepted Start")
			}
			for i := 0; i < 2; i++ {
				if scenario.root != "" {
					// Root exit is a no-effect observation while this unknown helper
					// remains held. Expiring that observation cannot signal it.
					ctx, cancel := context.WithCancel(context.Background())
					marked := &settlementContext{
						Context: ctx,
						waiting: make(chan struct{}),
					}
					pending := settlementCancel(child, marked)
					settlementReceive(t, marked.waiting)
					cancel()
					result := settlementReceive(t, pending)
					var failure *domain.NativeFailure
					if !errors.As(result.err, &failure) || !failure.Unknown {
						t.Fatal("unresolved helper fabricated a cancellation ACK", result)
					}
				} else if _, err := f.route.Stop(context.Background(), start); err != nil {
					t.Fatal(err)
				}
			}
			if f.host.process.waits.Load() != 1 || f.host.calls.Load() != 1 || f.host.starts.Load() != 1 || f.host.stops.Load() != 0 || f.reservation.calls != 1 || f.preparer.RetainedHandle() != start {
				t.Fatal("fence replaced ownership or retried an effect")
			}
		})
	}
}

func TestWatchdogLostOrMalformedStartNeverResends(t *testing.T) {
	for _, reply := range []string{"lost", "malformed", "lost-prepared", "start-error"} {
		t.Run(reply, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.host.reply = reply
			f.prepare(t)
			_, err := f.route.Dispatch(context.Background())
			if err == nil {
				t.Fatal("unknown accepted")
			}
			f.settle(t)
			_, err = f.route.Dispatch(context.Background())
			expected := int32(1)
			if reply == "lost-prepared" || reply == "start-error" {
				expected = 0
			}
			if err == nil || f.host.calls.Load() != 1 || f.host.starts.Load() != expected || f.preparer.RetainedHandle() == "" {
				t.Fatal("unknown replacement")
			}
		})
	}
}

func TestWatchdogLostOrRefusedStopFreezesWithoutReplacement(t *testing.T) {
	for _, reply := range []string{"lost-stop", "refused-stop"} {
		t.Run(reply, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.host.reply = reply
			f.prepare(t)
			start := f.start(t)
			for i := 0; i < 2; i++ {
				_, _ = f.route.Stop(context.Background(), start)
			}
			f.settle(t)
			out, err := f.read(start)
			if err != nil || out.State != process.Unknown || out.Observation.GroupCleanup != process.CleanupUnverified || out.Observation.DescendantCleanup != process.CleanupUnverified || f.host.stops.Load() != 1 || f.host.calls.Load() != 1 {
				t.Fatal("control uncertainty escaped", out, err)
			}
		})
	}
}

func TestWatchdogRootExitSurvivesOpenPipesAndLostChannel(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	start := f.start(t)
	prepare := <-f.host.frames
	id := prepare["id"]
	f.emit(t, map[string]any{
		"type":   "exit",
		"id":     id,
		"code":   0,
		"signal": nil,
	})
	f.emit(t, map[string]any{
		"type": "stdout",
		"id":   id,
		"data": "QQ==",
	})
	live, err := f.read(start)
	if err != nil || live.State != process.Unknown || live.Observation.Root != process.RootExited || !live.Observation.Waited || live.Observation.OutputDrained {
		t.Fatal("root hidden behind helper/descendant Wait", live, err)
	}
	select {
	case <-f.child().done:
		t.Fatal("root exit settled retained helper")
	default:
	}
	ctx := &settlementContext{
		Context: context.Background(),
		waiting: make(chan struct{}),
	}
	cancel := settlementCancel(f.child(), ctx)
	settlementReceive(t, ctx.waiting)
	f.settle(t) // No close observation: descendant pipes/helper are unknown.
	result := settlementReceive(t, cancel)
	if result.err != nil || result.receipt.Status != process.CancelStatusAlreadyTerminal || f.host.stops.Load() != 0 {
		t.Fatal("exited root caused a new cleanup control", result)
	}
	out, err := f.read(start)
	if err != nil || out.State != process.Unknown || out.Observation.Root != process.RootExited || !out.Observation.Waited || out.Observation.OutputDrained || out.Observation.ExitCode == nil || *out.Observation.ExitCode != 0 || string(out.Observation.Stdout) != "A" {
		t.Fatal("root fact erased or false drain", out, err)
	}
}

func TestWatchdogOriginalResponseDoesNotOwnExecutionLifetime(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	response, cancel := context.WithCancel(context.Background())
	start, err := f.route.Dispatch(response)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	prepare := <-f.host.frames
	id := prepare["id"]
	f.emit(t, map[string]any{
		"type": "stdout",
		"id":   id,
		"data": "QQ==",
	})
	f.emit(t, map[string]any{
		"type":   "exit",
		"id":     id,
		"code":   0,
		"signal": nil,
	})
	f.emit(t, map[string]any{
		"type":   "close",
		"id":     id,
		"code":   0,
		"signal": nil,
	})
	f.settle(t)
	out, err := f.read(start)
	if err != nil || !out.Observation.Waited || string(out.Observation.Stdout) != "A" || f.host.stops.Load() != 0 {
		t.Fatal("outer response owned helper", out, err)
	}
}

func TestWatchdogOutputLimitRetainsTruthWithoutInventedBytes(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	start := f.start(t)
	prepare := <-f.host.frames
	f.emit(t, map[string]any{
		"type": "stdout",
		"id":   prepare["id"],
		"data": "QQ==",
	})
	f.emit(t, map[string]any{
		"type": "output-limit",
		"id":   prepare["id"],
	})
	f.settle(t)
	out, err := f.read(start)
	if err != nil || out.State != process.Unknown || !out.Observation.OutputLimitReached || out.Observation.OutputDrained || string(out.Observation.Stdout) != "A" || out.Observation.StdoutBytes != 1 {
		t.Fatal("output limit erased or synthetic bytes", out, err)
	}
}

type watchdogWriteFault struct {
	writes int
	closed bool
	short  bool
}

func (*watchdogWriteFault) Read([]byte) (int, error) {
	return 0, io.EOF
}
func (c *watchdogWriteFault) Write(raw []byte) (int, error) {
	c.writes++
	if c.short {
		return len(raw) - 1, nil
	}
	return 0, errors.New("synthetic write backpressure")
}
func (c *watchdogWriteFault) Close() error {
	c.closed = true
	return nil
}
func (*watchdogWriteFault) SetReadDeadline(time.Time) error  { return nil }
func (*watchdogWriteFault) SetWriteDeadline(time.Time) error { return nil }

func TestWatchdogPartialOrBackpressuredReleaseConsumesAttempt(t *testing.T) {
	for _, short := range []bool{true, false} {
		c, _ := eventFixture()
		channel := &watchdogWriteFault{short: short}
		c.channel, c.startSent, c.readySeen = channel, false, false
		ctx, cancel := context.WithDeadline(context.Background(), c.deadline)
		defer cancel()
		for i := 0; i < 2; i++ {
			if c.send(ctx, watchdogControl{
				Type: "start",
				ID:   c.id,
			}) == nil {
				t.Fatal("write accepted")
			}
		}
		if channel.writes != 1 || !channel.closed || !c.uncertain {
			t.Fatal("release reissued")
		}
	}
}
func TestWatchdogQualificationAndMeasurementRemainMandatory(t *testing.T) {
	for _, phase := range []string{"measurement", "qualification"} {
		t.Run(phase, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.prepare(t)
			if phase == "measurement" {
				f.preparer.boundary.measure = func(context.Context, Command, *confinedLaunch) (launchMeasurement, error) {
					return nil, errors.New("synthetic refusal")
				}
			} else {
				f.evidence.err = errors.New("synthetic refusal")
			}
			_, err := f.route.Dispatch(context.Background())
			if err == nil || f.host.calls.Load() != 0 {
				t.Fatal("qualification bypass")
			}
		})
	}
}
func TestWatchdogRetainsSameInvocationAndSealsHelper(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	first := f.preparer.selected
	same, err := f.preparer.Prepare(context.Background(), sampleInvocation())
	if err != nil || same != first {
		t.Fatal("replaced selection")
	}
	changed := sampleInvocation()
	changed.Input = []byte("changed")
	if _, err = f.preparer.Prepare(context.Background(), changed); err == nil {
		t.Fatal("input rebind")
	}
	if first.Seal().Digest == first.Prepared.Seal().Digest {
		t.Fatal("helper omitted from reservation seal")
	}
	invalid := sampleInvocation()
	invalid.Arguments = []string{string([]byte{0xff})}
	if _, err := f.preparer.Prepare(context.Background(), invalid); err == nil {
		t.Fatal("lossy JSON command selection")
	}
	for _, change := range []func(*ExecutablePin){func(p *ExecutablePin) { p.SHA256 = "bad" }, func(p *ExecutablePin) { p.Path = "farol-backend" }, func(p *ExecutablePin) { *p = ExecutablePin{} }} {
		engine := f.preparer.boundary.engine
		change(&engine)
		if _, err := NewSupervisedPreparer("cli", f.preparer.base.template, f.preparer.boundary.policy, engine, context.Background(), f.clock); err == nil {
			t.Fatal("unpinned helper")
		}
	}
	if _, err := NewSupervisedPreparer("cli", f.preparer.base.template, nil, f.preparer.boundary.engine, context.Background(), f.clock); err == nil {
		t.Fatal("nil Seatbelt")
	}
}
func TestWatchdogCancelConsumesSingleRetainedControl(t *testing.T) {
	f := newWatchdogFixture(t)
	f.prepare(t)
	start := f.start(t)
	for i := 0; i < 2; i++ {
		if _, err := f.route.Stop(context.Background(), start); err != nil {
			t.Fatal(err)
		}
	}
	if f.host.stops.Load() != 1 {
		t.Fatal("repeat stop")
	}
	f.settle(t)
	out, err := f.read(start)
	if err != nil || out.State != process.Unknown || out.Observation.Waited {
		t.Fatal("stop ACK promoted", out, err)
	}
}
func eventFixture() (*watchdogChild, *bytes.Buffer) {
	out := &bytes.Buffer{}
	c := newWatchdogChild(&watchdogTestProcess{ended: make(chan error, 1)}, nil, time.Now().Add(time.Minute), &watchdogClock{now: time.Now()}, out, io.Discard)
	c.id = strings.Repeat("a", 64)
	c.preparedSeen = true
	c.startSent = true
	c.readySeen = true
	return c, out
}
func TestWatchdogPrivateParserFreezesMalformedOversizeAndCrossedEvents(t *testing.T) {
	for _, raw := range []string{
		`{"type":"stdout","id":"wrong","data":"QQ=="}`,
		`{"type":"stdout","id":"` + strings.Repeat("a", 64) + `","data":"QQ==","data":"Qg=="}`,
		`{"type":"stdout","id":"` + strings.Repeat("a", 64) + `","data":"invalid"}`,
		`{"type":"close","id":"` + strings.Repeat("a", 64) + `","code":0,"signal":9}`,
		`{"type":"signal-refused","id":"` + strings.Repeat("a", 64) + `"}`,
		`{"type":"stdout","id":"` + strings.Repeat("a", 64) + `","data":"` + strings.Repeat("A", watchdogFrameLimit) + `"}`,
	} {
		t.Run(raw[:20], func(t *testing.T) {
			c, out := eventFixture()
			if c.event([]byte(raw)) == nil {
				t.Fatal("malformed accepted")
			}
			c.fence()
			valid := []byte(`{"type":"stdout","id":"` + c.id + `","data":"QQ=="}`)
			if c.event(valid) == nil || out.Len() != 0 {
				t.Fatal("fence corrected/replayed")
			}
		})
	}
	c, _ := eventFixture()
	c.bytes = process.MaximumOutput
	if c.event([]byte(`{"type":"stdout","id":"`+c.id+`","data":"QQ=="}`)) == nil {
		t.Fatal("total output overflow")
	}
}
func TestWatchdogPreservesKnownRootWhenHelperWaitIsUnknown(t *testing.T) {
	c, _ := eventFixture()
	if err := c.event([]byte(`{"type":"close","id":"` + c.id + `","code":0,"signal":null}`)); err != nil {
		t.Fatal(err)
	}
	c.process.(*watchdogTestProcess).ended <- errors.New("unknown helper Wait")
	out, err := c.Wait()
	if err != nil || !out.Waited || out.Code == nil || *out.Code != 0 || !out.Drained {
		t.Fatal("root erased or cleanup forged", out, err)
	}
	if _, err = c.Wait(); err == nil {
		t.Fatal("repeat Wait")
	}
}

// CPU measurement ownership only; no physical or enforcement evidence.
type watchdogMeasurementDouble struct {
	recheck func(context.Context) error
	closes  int
}

func (m *watchdogMeasurementDouble) Recheck(ctx context.Context) error {
	if m.recheck != nil {
		return m.recheck(ctx)
	}
	return ctx.Err()
}
func (m *watchdogMeasurementDouble) Close() {
	m.closes++
}

// CPU doubles shared by the supervised route tests. No exec.Cmd, measurement,
// shell, signal or provider is invoked by these values.
type watchdogClock struct {
	mutex sync.Mutex
	now   time.Time
}

func (c *watchdogClock) Now() time.Time {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.now
}
func (c *watchdogClock) advance(d time.Duration) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.now = c.now.Add(d)
}

type watchdogLease struct {
	mutex      sync.Mutex
	binding    authority.Binding
	deadline   time.Time
	snapshot   authority.Snapshot
	inspecting atomic.Bool
	revoked    bool
}

func (e *watchdogLease) Binding() authority.Binding { return e.binding }
func (e *watchdogLease) Deadline() time.Time        { return e.deadline }
func (e *watchdogLease) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	e.mutex.Lock()
	defer e.mutex.Unlock()
	if id != e.binding.ParticipantID {
		return errors.New("wrong participant")
	}
	e.inspecting.Store(true)
	defer e.inspecting.Store(false)
	if e.revoked {
		return inspect(authority.Snapshot{})
	}
	p, a := e.snapshot.Participant.Clone(), e.snapshot.Approval.Clone()
	return inspect(authority.Snapshot{
		Participant: &p,
		Approval:    &a,
	})
}
func (e *watchdogLease) change(f func(*authority.Snapshot)) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	f(&e.snapshot)
}

type watchdogReservation struct {
	lease  *watchdogLease
	calls  int
	intent process.Intent
}

func (r *watchdogReservation) ReserveProcess(_ context.Context, i process.Intent) (*repoport.ProcessReceipt, error) {
	if r.lease.inspecting.Load() {
		panic("reservation under owner gate")
	}
	r.calls++
	r.intent = i
	return &repoport.ProcessReceipt{
		Status: repoport.Reserved,
		Intent: i,
	}, nil
}
func sampleInvocation() process.Invocation {
	return process.Invocation{
		RuntimeID:   "cli",
		SessionID:   "session",
		ModelID:     "model",
		AdmissionID: "authority",
		Arguments:   []string{"arg"},
		Input:       []byte("input"),
	}
}

func TestRootScopedSupervisedEnvironmentComesFromFrozenPolicy(t *testing.T) {
	// CPU-only constructor evidence: no child, filesystem or host qualification.
	t.Setenv("FAROL_TEST_AMBIENT", "must-not-be-inherited")
	for _, write := range []bool{false, true} {
		for _, explicit := range []bool{false, true} {
			f := platformFixtureCPU(t)
			template := copyCommand(f.original)
			template.Binding, template.Confinement = nil, nil
			template.Args, template.Input = nil, nil
			template.Write = write
			expected := seatbeltEnvironment(f.policy, write)
			template.Environment = nil
			if explicit {
				template.Environment = slices.Clone(expected)
			}
			preparer, err := NewRootScopedSupervisedPreparer("cli", template, f.policy, f.strategy(t), context.Background(), f.clock, nil)
			if err != nil {
				t.Fatal(err)
			}
			if explicit {
				template.Environment[0] = "HOME=/changed"
			}
			f.policy.Executables[0].Path = "/changed/bash"
			f.policy.Home, f.policy.Scratch = "/changed/home", "/changed/scratch"
			if !slices.Equal(preparer.base.template.Environment, expected) ||
				!slices.Equal(preparer.boundary.policy.Environment(write), expected) {
				t.Fatalf("environment changed after selection (write=%v, explicit=%v)", write, explicit)
			}
		}
	}
}

func TestRootScopedSupervisedEnvironmentRejectsCallerOverrides(t *testing.T) {
	for _, name := range []string{"empty", "ambient", "loader", "path", "home", "write-mode"} {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			template := copyCommand(f.original)
			template.Binding, template.Confinement = nil, nil
			template.Args, template.Input = nil, nil
			switch name {
			case "empty":
				template.Environment = []string{}
			case "ambient":
				template.Environment = append(template.Environment, "PRIVATE_TOKEN=synthetic")
			case "loader":
				template.Environment = append(template.Environment, "DYLD_INSERT_LIBRARIES=/untrusted.dylib")
			case "path":
				template.Environment[3] = "PATH=/untrusted/bin"
			case "home":
				template.Environment[0] = "HOME=/untrusted"
			case "write-mode":
				template.Environment = seatbeltEnvironment(f.policy, !template.Write)
			}
			preparer, err := NewRootScopedSupervisedPreparer("cli", template, f.policy, f.strategy(t), context.Background(), f.clock, nil)
			if err == nil || preparer != nil {
				t.Fatal("caller environment override accepted")
			}
		})
	}
}

// Full service sequencing with fake platform facts, measurement and helper IPC.
// This exercises the production join but proves no native platform or release.
func newPlatformWatchdogFixture(t *testing.T) (*watchdogFixture, platformFixture) {
	t.Helper()
	f := newWatchdogFixture(t)
	pf := platformFixtureCPU(t)
	pf.clock.value = f.clock.Now()
	pf.policy.Snapshot.Participant.Grant.Identity = f.lease.binding.Identity
	pf.policy.Snapshot.Participant.Grant.ExpiresAt = f.lease.snapshot.Participant.Grant.ExpiresAt
	pf.policy.Snapshot.Approval.ExpiresAt = f.lease.snapshot.Approval.ExpiresAt
	f.lease.snapshot = pf.policy.Snapshot
	template := copyCommand(pf.original)
	template.Binding, template.Confinement = nil, nil
	template.Args, template.Input = nil, nil
	preparer, err := NewRootScopedSupervisedPreparer("cli", template, pf.policy, pf.strategy(t), context.Background(), f.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	preparer.boundary.host = f.host
	preparer.boundary.measure = f.preparer.boundary.measure
	f.preparer = preparer
	return f, pf
}

func TestRootScopedPlatformWatchdogUsesOriginalReservationAndOneRelease(t *testing.T) {
	f, pf := newPlatformWatchdogFixture(t)
	f.prepare(t)
	if f.reservation.calls != 0 || f.host.calls.Load() != 0 || f.measurements.Load() != 0 {
		t.Fatal("selection caused execution effects")
	}
	selected := f.preparer.boundary.platform
	if selected == nil || selected.frozen.deadline.set {
		t.Fatal("deadline bound before original reservation")
	}
	start := f.start(t)
	prepare, release := <-f.host.frames, <-f.host.frames
	if f.host.engine != pf.descriptor.Backend {
		t.Fatal("the watchdog is not the engine's own measured image", f.host.engine)
	}
	if f.reservation.calls != 1 || f.host.starts.Load() != 1 || f.measurements.Load() != 1 ||
		prepare["executable"] != seatbeltExecutable || prepare["deadlineAt"] != float64(f.lease.deadline.UnixMilli()) || release["type"] != "start" ||
		!selected.frozen.deadline.value.Equal(f.lease.deadline) {
		t.Fatal("reservation/wrapper/deadline/release mismatch")
	}
	f.emit(t, map[string]any{
		"type": "stdout",
		"id":   prepare["id"],
		"data": "T0s=",
	})
	f.emit(t, map[string]any{
		"type":   "close",
		"id":     prepare["id"],
		"code":   0,
		"signal": nil,
	})
	f.settle(t)
	result, err := f.read(start)
	if err != nil || result.State != process.Exited || string(result.Observation.Stdout) != "OK" || !result.Observation.Waited || !result.Observation.OutputDrained ||
		result.Observation.DescendantCleanup != process.CleanupUnverified {
		t.Fatal(result, err)
	}
	again, err := f.route.Dispatch(context.Background())
	if err != nil || again == "" || again != start || f.host.starts.Load() != 1 || f.reservation.calls != 1 {
		t.Fatal("original result was not retained without another dispatch", again, err)
	}
}

func TestRootScopedPlatformWatchdogRejectsDriftBeforeHelperAndRelease(t *testing.T) {
	for _, stage := range []string{"before-helper", "after-prepared"} {
		t.Run(stage, func(t *testing.T) {
			f, pf := newPlatformWatchdogFixture(t)
			f.prepare(t)
			drift := func() {
				value := pf.facts.files[pf.descriptor.Backend.Path]
				value.sha256 = strings.Repeat("9", 64)
				pf.facts.files[pf.descriptor.Backend.Path] = value
			}
			if stage == "before-helper" {
				drift()
			} else {
				f.host.beforePrepared = drift
			}
			_, err := f.route.Dispatch(context.Background())
			if err == nil || f.host.starts.Load() != 0 {
				t.Fatal("unqualified command released")
			}
			expectedHelpers := int32(0)
			if stage == "after-prepared" {
				expectedHelpers = 1
				f.settle(t)
			}
			if f.host.calls.Load() != expectedHelpers {
				t.Fatal("unexpected helper lifecycle")
			}
			_, err = f.route.Dispatch(context.Background())
			if err == nil || f.host.calls.Load() != expectedHelpers || f.reservation.calls != 1 {
				t.Fatal("refused operation replayed")
			}
		})
	}
}

func TestRootScopedPlatformWatchdogSealsSupportAndCannotUsePendingMarker(t *testing.T) {
	f, pf := newPlatformWatchdogFixture(t)
	f.prepare(t)
	first := f.preparer.selected.Seal()
	if f.preparer.boundary.policy.qualification.Qualify(context.Background(), f.preparer.selected.command) == nil {
		t.Fatal("selection marker accepted a direct execution")
	}
	pf.descriptor.QualificationSHA256 = strings.Repeat("7", 64)
	f.preparer.boundary.strategy = pf.strategy(t)
	// A changed support selection cannot reuse the already selected reservation.
	invocation := sampleInvocation()
	if _, err := f.preparer.Prepare(context.Background(), invocation); err == nil {
		t.Fatal("changed support reused selected intent")
	}
	if f.preparer.selected.Seal() != first || f.host.calls.Load() != 0 || f.reservation.calls != 0 {
		t.Fatal("selection was replaced")
	}
}

func TestRootScopedPlatformWatchdogPreservesUnknownRelease(t *testing.T) {
	f, _ := newPlatformWatchdogFixture(t)
	f.host.reply = "lost"
	f.prepare(t)
	_, err := f.route.Dispatch(context.Background())
	if err == nil || f.host.starts.Load() != 1 || f.preparer.RetainedHandle() == "" {
		t.Fatal("missing release response lost original attempt")
	}
	f.settle(t)
	_, err = f.route.Dispatch(context.Background())
	if err == nil || f.host.starts.Load() != 1 || f.host.calls.Load() != 1 || f.reservation.calls != 1 {
		t.Fatal("unknown operation was dispatched again")
	}
}

func TestRootScopedPlatformRejectsUnsupportedScopeBeforeReservation(t *testing.T) {
	for _, mode := range []string{"nested", "remote", "filesystem"} {
		t.Run(mode, func(t *testing.T) {
			f, pf := newPlatformWatchdogFixture(t)
			value := pf.facts.directories[pf.original.Root]
			switch mode {
			case "nested":
				value.nested = true
			case "remote":
				value.local = false
			case "filesystem":
				value.filesystem = "nfs"
			}
			pf.facts.directories[pf.original.Root] = value
			_, err := f.preparer.Prepare(context.Background(), process.Invocation(sampleInvocation()))
			var native *domain.NativeFailure
			if !errors.As(err, &native) || !native.FilesystemUnsupported || native.Unknown || f.reservation.calls != 0 || f.host.calls.Load() != 0 {
				t.Fatal("unsupported filesystem reached reservation or lost its classification", err)
			}
		})
	}
}

// CPU doubles only: the existing in-memory IPC peer and exact helper Wait.
// These tests do not execute a native process or qualify descendant cleanup.
func newSupervisorWatchdogFixture(t *testing.T, rootScoped bool) *watchdogFixture {
	t.Helper()
	f := newWatchdogFixture(t)
	if rootScoped {
		selection := f.preparer.boundary.policy.selection
		participant, approval := selection.Snapshot.Participant.Clone(), selection.Snapshot.Approval.Clone()
		selection.Snapshot.Participant, selection.Snapshot.Approval = &participant, &approval
		selection.FilePolicy, selection.Git = authority.RootScopedFiles, RootScopedGit
		selection.Snapshot.Participant.Grant.FilePolicy = authority.RootScopedFiles
		selection.Snapshot.Approval.FilePolicy = authority.RootScopedFiles
		policy, err := NewSeatbelt(selection, f.evidence)
		if err != nil {
			t.Fatal(err)
		}
		f.preparer.base.template.Environment = policy.Environment(f.preparer.base.template.Write)
		f.preparer.base.qualification = policy
		f.preparer.boundary.policy = policy
		f.lease.snapshot = selection.Snapshot
	}
	f.host.holdWait = true
	f.prepare(t)
	return f
}

func supervisorWatchdogEvent(t *testing.T, f *watchdogFixture, kind string) {
	t.Helper()
	c := f.child().process.(*watchdogChild)
	// Feed the real decoder synchronously so intermediate reads need no polling
	// or timing assumptions. The transport receiver still owns its EOF/fence.
	event := map[string]any{
		"type": kind,
		"id":   c.id,
	}
	switch kind {
	case "stdout":
		event["data"] = "AP8=" // Synthetic binary output: NUL, 0xff.
	case "exit", "close":
		event["code"], event["signal"] = 7, nil
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.event(raw); err != nil {
		t.Fatal(err)
	}
}

func finishSupervisorWatchdog(t *testing.T, f *watchdogFixture, helperErr error) {
	t.Helper()
	if err := f.host.peer.Close(); err != nil {
		t.Fatal(err)
	}
	f.host.process.ended <- helperErr
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := f.child().WaitForCompletion(ctx); err != nil {
		t.Fatal("CPU helper did not settle", err)
	}
	if f.host.process.waits.Load() != 1 || f.host.calls.Load() != 1 || f.host.starts.Load() != 1 || f.reservation.calls != 1 {
		t.Fatal("original helper ownership or dispatch count changed")
	}
}

func readSupervisorWatchdog(t *testing.T, f *watchdogFixture, handle string) *process.Reading {
	t.Helper()
	out, err := f.read(handle)
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	return out
}

func requireSupervisorRootFacts(t *testing.T, out *process.Reading, drained bool) {
	t.Helper()
	if out.Observation.Root != process.RootExited || !out.Observation.Waited || out.Observation.ExitCode == nil || *out.Observation.ExitCode != 7 ||
		out.Observation.ExitSignal != 0 || out.Observation.OutputDrained != drained || string(out.Observation.Stdout) != "\x00\xff" ||
		out.Observation.GroupCleanup != process.CleanupUnverified || out.Observation.DescendantCleanup != process.CleanupUnverified {
		t.Fatalf("root/output facts lost or cleanup promoted: %+v", out)
	}
}

func TestWatchdogSupervisorKnownExitRequiresRootScopedSelectionAndHelperWait(t *testing.T) {
	for _, rootScoped := range []bool{true, false} {
		name := "legacy"
		if rootScoped {
			name = "approved-roots-v1"
		}
		t.Run(name, func(t *testing.T) {
			f := newSupervisorWatchdogFixture(t, rootScoped)
			start := f.start(t)
			pending := process.SupervisorState("")
			pendingState := process.Unknown
			if rootScoped {
				pending = process.SupervisorRunning
				pendingState = process.Running
			}
			initial := readSupervisorWatchdog(t, f, start)
			if initial.Observation.Supervisor != pending || initial.State != process.Running {
				t.Fatal("supervisor selected outside approved roots or start changed", initial)
			}
			supervisorWatchdogEvent(t, f, "stdout")
			for _, kind := range []string{"exit", "close"} {
				supervisorWatchdogEvent(t, f, kind)
				out := readSupervisorWatchdog(t, f, start)
				requireSupervisorRootFacts(t, out, kind == "close")
				if out.Observation.Supervisor != pending || out.State != pendingState {
					t.Fatal("root facts alone supplied helper completion", out)
				}
				select {
				case <-f.child().done:
					t.Fatal("root close completed the held helper")
				default:
				}
			}
			finishSupervisorWatchdog(t, f, nil)
			for range 2 {
				out := readSupervisorWatchdog(t, f, start)
				requireSupervisorRootFacts(t, out, true)
				state, supervisor := process.Unknown, process.SupervisorState("")
				if rootScoped {
					state, supervisor = process.Exited, process.SupervisorExited
				}
				if out.State != state || out.Observation.Supervisor != supervisor || out.Observation.CancelRequested || f.preparer.RetainedHandle() != start {
					t.Fatal("known supervisor result lost or legacy uncertainty cleared", out)
				}
			}
		})
	}
}

func TestWatchdogSupervisorHelperFailureAndIPCFenceRemainUnknown(t *testing.T) {
	for _, fence := range []bool{false, true} {
		name := "helper-wait-failure"
		if fence {
			name = "ipc-fence"
		}
		t.Run(name, func(t *testing.T) {
			f := newSupervisorWatchdogFixture(t, true)
			start := f.start(t)
			supervisorWatchdogEvent(t, f, "stdout")
			supervisorWatchdogEvent(t, f, "close")
			helperErr := errors.New("synthetic unknown helper Wait")
			if fence {
				c := f.child().process.(*watchdogChild)
				f.emit(t, map[string]any{
					"type": "stdout",
					"id":   "crossed-resource",
					"data": "QQ==",
				})
				select {
				case <-c.failed:
				case <-time.After(time.Second):
					t.Fatal("crossed IPC event did not fence the original receiver")
				}
				out := readSupervisorWatchdog(t, f, start)
				requireSupervisorRootFacts(t, out, true)
				if out.Observation.Supervisor != process.SupervisorUnknown || out.State != process.Unknown {
					t.Fatal("IPC uncertainty hidden behind outstanding helper Wait", out)
				}
				helperErr = nil // A later successful helper Wait cannot clear this fence.
			}
			finishSupervisorWatchdog(t, f, helperErr)
			for range 2 {
				out := readSupervisorWatchdog(t, f, start)
				requireSupervisorRootFacts(t, out, !fence)
				if out.Observation.Supervisor != process.SupervisorUnknown || out.State != process.Unknown {
					t.Fatal("uncertain helper/IPC upgraded to Exited", out)
				}
			}
		})
	}
}

func TestWatchdogSupervisorCancellationRequiresAcknowledgedStopAndObservedExit(t *testing.T) {
	for _, reply := range []string{"", "refused-stop"} {
		name := "acknowledged-stop"
		if reply != "" {
			name = reply
		}
		t.Run(name, func(t *testing.T) {
			f := newSupervisorWatchdogFixture(t, true)
			f.host.reply = reply
			start := f.start(t)
			supervisorWatchdogEvent(t, f, "stdout")
			out := readSupervisorWatchdog(t, f, start)
			if out.State != process.Running || out.Observation.Supervisor != process.SupervisorRunning {
				t.Fatal("held helper prematurely settled", out)
			}
			// Publish the root only after the original live stop is dispatched,
			// before its ACK/refusal. Already-reaped cancellation is separate.
			f.host.beforeStop = func() { supervisorWatchdogEvent(t, f, "close") }
			cancel, err := f.route.Stop(context.Background(), start)
			status := process.CancelStatusRequested
			if reply != "" {
				status = process.CancelStatusUnknown
			}
			if err != nil || cancel != status || f.host.stops.Load() != 1 {
				t.Fatal("stop evidence changed or control replayed", cancel, err)
			}
			finishSupervisorWatchdog(t, f, nil)
			out = readSupervisorWatchdog(t, f, start)
			requireSupervisorRootFacts(t, out, reply == "")
			state, supervisor := process.Unknown, process.SupervisorUnknown
			if reply == "" {
				state, supervisor = process.Exited, process.SupervisorExited
			}
			if out.State != state || out.Observation.Supervisor != supervisor || !out.Observation.CancelRequested {
				t.Fatal("stop settlement or observed exit evidence lost", out)
			}
		})
	}
}

func TestWatchdogSupervisorAcknowledgedCancellationKeepsRunningReadUntilWait(t *testing.T) {
	f := newSupervisorWatchdogFixture(t, true)
	start := f.start(t)
	receipt, err := f.route.Stop(context.Background(), start)
	if err != nil || receipt != process.CancelStatusRequested || f.host.stops.Load() != 1 {
		t.Fatal("original stop was not acknowledged", receipt, err)
	}
	out := readSupervisorWatchdog(t, f, start)
	if out.State != process.Running || out.Observation.Supervisor != process.SupervisorRunning || out.Observation.Root != process.RootRunning ||
		out.Observation.Waited || out.Observation.OutputDrained || !out.Observation.CancelRequested || out.Observation.GroupCleanup != process.CleanupPending || out.Observation.DescendantCleanup != process.CleanupPending {
		t.Fatal("acknowledged stop poisoned running progress or supplied completion", out)
	}
	select {
	case <-f.child().done:
		t.Fatal("acknowledged stop supplied original helper Wait")
	default:
	}
	supervisorWatchdogEvent(t, f, "stdout")
	supervisorWatchdogEvent(t, f, "close")
	finishSupervisorWatchdog(t, f, nil)
	out = readSupervisorWatchdog(t, f, start)
	requireSupervisorRootFacts(t, out, true)
	if out.State != process.Exited || out.Observation.Supervisor != process.SupervisorExited || !out.Observation.CancelRequested || f.host.stops.Load() != 1 {
		t.Fatal("acknowledged stop and original Wait did not settle observed exit", out)
	}
}

func TestChildSupervisorWaitRequiresCompleteUnfencedEvidence(t *testing.T) {
	for _, name := range []string{"known", "legacy", "prior-unknown", "helper-unverified", "root-unwaited", "undrained", "wait-error", "stop-attempted", "stop-unknown"} {
		t.Run(name, func(t *testing.T) {
			code := 7
			result := waited{result: exit{
				Code:             &code,
				Waited:           true,
				Drained:          true,
				supervisorExited: true,
			}}
			root := &ownedDouble{result: make(chan waited, 1)}
			c := &Child{
				handle:      "cpu-child",
				process:     root,
				supervisor:  process.SupervisorRunning,
				root:        process.RootRunning,
				group:       process.CleanupPending,
				descendants: process.CleanupPending,
				done:        make(chan struct{}),
			}
			switch name {
			case "legacy":
				c.supervisor = ""
			case "prior-unknown":
				c.supervisor = process.SupervisorUnknown
			case "helper-unverified":
				result.result.supervisorExited = false
			case "root-unwaited":
				result.result.Waited = false
			case "undrained":
				result.result.Drained = false
			case "wait-error":
				result.err = errors.New("synthetic unknown root Wait")
			case "stop-attempted", "stop-unknown":
				if name == "stop-unknown" {
					root.killError = errors.New("synthetic unknown stop")
				}
				receipt, err := c.Cancel(context.Background())
				status := process.CancelStatusRequested
				if name == "stop-unknown" {
					status = process.CancelStatusUnknown
				}
				if err != nil || receipt == nil || receipt.Status != status || root.killCount() != 1 {
					t.Fatal(receipt, err)
				}
			}
			root.result <- result
			c.wait()
			out, err := c.Read(context.Background(), process.Window{})
			want := process.SupervisorUnknown
			if name == "known" || name == "stop-attempted" {
				want = process.SupervisorExited
			} else if name == "legacy" {
				want = ""
			}
			if err != nil || out == nil || out.Supervisor != want ||
				out.GroupCleanup != process.CleanupUnverified || out.DescendantCleanup != process.CleanupUnverified {
				t.Fatal("incomplete evidence upgraded or cleanup forged", out, err)
			}
			if name == "known" {
				ack, err := c.Cancel(context.Background())
				if err != nil || ack.Status != process.CancelStatusAlreadyTerminal || root.killCount() != 0 {
					t.Fatal("reaped helper cancellation attempted a signal", ack, err)
				}
				after, err := c.Read(context.Background(), process.Window{})
				if err != nil || after.Supervisor != process.SupervisorExited || after.GroupCleanup != process.CleanupUnverified || after.DescendantCleanup != process.CleanupUnverified {
					t.Fatal("no-effect cancellation lost helper Wait or invented cohort proof", after, err)
				}
			}
			if result.err == nil && result.result.Waited && (out.Root != process.RootExited || !out.Waited || out.ExitCode == nil || *out.ExitCode != code || out.OutputDrained != result.result.Drained) {
				t.Fatal("known root evidence lost", out)
			}
			if (result.err != nil || !result.result.Waited) && (out.Root != process.RootRunning || out.Waited || out.ExitCode != nil || out.OutputDrained) {
				t.Fatal("failed root Wait invented exit facts", out)
			}
		})
	}
}

// CPU-only boundary and manual timers: these cases control callback ordering,
// not native scheduling, signal delivery, descendant cleanup or runtime timing.
func TestCurrentWatchPreservesOriginalDeadlineStopReason(t *testing.T) {
	for _, test := range []struct {
		name          string
		first         string
		elapsed       time.Duration
		timedOut      bool
		authorityLost bool
	}{
		{name: "watch-at-deadline", first: "watch", elapsed: 15 * time.Second, timedOut: true, authorityLost: true},
		{
			name:          "watch-after-deadline",
			first:         "watch",
			elapsed:       15*time.Second + time.Millisecond,
			timedOut:      true,
			authorityLost: true,
		},
		{name: "deadline-first", first: "deadline", elapsed: 15 * time.Second, timedOut: true},
		{name: "denial-before-deadline", first: "watch", elapsed: 15*time.Second - time.Millisecond, authorityLost: true},
		{name: "cancel-before-deadline", first: "cancel", elapsed: 15*time.Second - time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, boundary, now, scheduled := fixture(t)
			started := now.Now()
			originalDeadline := started.Add(15 * time.Second)
			denied := false
			child := spawn(t, p, now, func(context.Context) error {
				if !now.Now().Before(originalDeadline) {
					return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
				}
				if denied {
					return errors.New("current owner denied")
				}
				return nil
			})
			if scheduled.at(0).duration != originalDeadline.Sub(started) {
				t.Error("selected deadline changed")
			}
			now.value, denied = started.Add(test.elapsed), true
			switch test.first {
			case "watch":
				scheduled.at(1).fire()
			case "deadline":
				scheduled.at(0).fire()
			case "cancel":
				if receipt, err := child.Cancel(context.Background()); err != nil || receipt == nil || receipt.Status != process.CancelStatusRequested {
					t.Error("original cancellation was not acknowledged", receipt, err)
				}
			}
			// Later callbacks and callers join the original stop. They cannot
			// reclassify a cancellation or denial chosen before the deadline.
			now.value = originalDeadline.Add(time.Second)
			scheduled.at(0).fire()
			scheduled.at(1).fire()
			if receipt, err := child.Cancel(context.Background()); err != nil || receipt == nil || receipt.Status != process.CancelStatusRequested {
				t.Error("joining cancellation changed the original acknowledgement", receipt, err)
			}
			select {
			case <-child.done:
				t.Error("stop acknowledgement supplied the original Wait")
			default:
			}
			pending, pendingErr := child.Read(context.Background(), process.Window{})
			finish(t, child, boundary, true)
			out, err := child.Read(context.Background(), process.Window{})
			if pendingErr != nil || pending == nil || pending.Root != process.RootRunning || pending.Waited || pending.OutputDrained ||
				pending.GroupCleanup != process.CleanupPending || pending.DescendantCleanup != process.CleanupPending {
				t.Fatal("stop request invented root completion or cleanup", pending, pendingErr)
			}
			if err != nil || out == nil || !out.CancelRequested || out.TimedOut != test.timedOut || out.AuthorityLost != test.authorityLost {
				t.Fatal("original stop reason changed", out, err)
			}
			if boundary.calls != 1 || boundary.root.killCount() != 1 || out.Root != process.RootExited || !out.Waited || !out.OutputDrained ||
				out.ExitCode == nil || *out.ExitCode != 0 || out.GroupCleanup != process.CleanupUnverified || out.DescendantCleanup != process.CleanupUnverified {
				t.Fatal("original start/stop/Wait ownership changed or cleanup was promoted", out)
			}
		})
	}
}

// Real release sequencing over CPU handles/IPC; no native command is launched.
func TestWatchdogRechecksRetainedInputsBeforeRelease(t *testing.T) {
	for _, mode := range []string{"current", "changed", "revoked-during-recheck", "partial-measurement"} {
		t.Run(mode, func(t *testing.T) {
			f := newWatchdogFixture(t)
			f.prepare(t)
			var prepared atomic.Bool
			checks := 0
			measurement := &watchdogMeasurementDouble{recheck: func(ctx context.Context) error {
				checks++
				if !prepared.Load() || f.lease.inspecting.Load() || f.host.starts.Load() != 0 {
					t.Fatal("measurement not rechecked between prepared and release, outside owner locks")
				}
				if mode == "changed" {
					return errors.New("synthetic original descriptor drift")
				}
				if mode == "revoked-during-recheck" {
					f.lease.change(func(s *authority.Snapshot) { s.Participant.Grant.Commands = authority.NoCommands })
				}
				return ctx.Err()
			}}
			original := f.preparer.boundary.measure
			f.preparer.boundary.measure = func(ctx context.Context, command Command, launch *confinedLaunch) (launchMeasurement, error) {
				previous, err := original(ctx, command, launch)
				if previous != nil {
					previous.Close()
				}
				if mode == "partial-measurement" {
					return measurement, errors.New("synthetic capture failure")
				}
				return measurement, err
			}
			f.host.beforePrepared = func() { prepared.Store(true) }
			_, err := f.route.Dispatch(context.Background())
			if measurement.closes != 1 {
				t.Fatal("original measurement not closed exactly once")
			}
			if mode == "current" {
				if err != nil || checks != 1 || f.host.starts.Load() != 1 {
					t.Fatal("current original measurement refused", err)
				}
				return
			}
			if err == nil || f.host.starts.Load() != 0 {
				t.Fatal("command released after refused measurement or authority loss")
			}
			if mode == "partial-measurement" {
				if checks != 0 || f.host.calls.Load() != 0 {
					t.Fatal("partial measurement reached helper")
				}
			} else if checks != 1 || f.host.calls.Load() != 1 {
				t.Fatal("original measurement/helper count changed")
			}
			_, err = f.route.Dispatch(context.Background())
			if err == nil || f.host.starts.Load() != 0 || measurement.closes != 1 {
				t.Fatal("failed attempt reopened or released")
			}
		})
	}
}

func TestWatchdogPendingStartCancellationUntilHandoff(t *testing.T) {
	for _, stall := range []bool{true, false} {
		f := newWatchdogFixture(t)
		f.prepare(t)
		if stall {
			f.host.reply = "stall"
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := f.route.Dispatch(ctx)
			done <- err
		}()
		<-f.host.frames
		if frame := <-f.host.frames; frame["type"] != "start" {
			t.Fatal(frame)
		}
		if stall {
			cancel()
		}
		select {
		case err := <-done:
			if stall != (err != nil) || stall && !strings.Contains(err.Error(), "UNKNOWN") {
				t.Fatal(stall, err)
			}
		case <-time.After(time.Second):
			cancel()
			f.host.peer.Close()
			<-done
			t.Fatal("pending start ignored cancellation")
		}
		cancel()
		if !stall {
			select {
			case <-f.child().done:
				t.Fatal("request ended live command")
			case <-time.After(20 * time.Millisecond):
			}
			f.host.peer.Close()
		}
		select {
		case <-f.child().done:
		case <-time.After(time.Second):
			t.Fatal("IPC remained open")
		}
		if f.host.starts.Load() != 1 || f.host.process.waits.Load() != 1 {
			t.Fatal("lost original waiter or repeated start")
		}
	}
}

// RetainedHandle reads the handle of the start that the selected launch retains,
// including a possible start of unknown outcome.
func (p *SupervisedPreparer) RetainedHandle() string {
	p.mutex.Lock()
	selected := p.selected
	p.mutex.Unlock()
	if selected == nil {
		return ""
	}
	selected.mutex.Lock()
	defer selected.mutex.Unlock()
	if selected.retained == nil {
		return ""
	}
	return selected.retained.Handle()
}
