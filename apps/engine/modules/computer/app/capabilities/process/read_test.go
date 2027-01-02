package process

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// liveObserver holds one READ guard over one command, to read it again under
// the same captured lifetime.
type liveObserver struct {
	s         *live
	guard     observationGuard
	workspace clientport.ObservationWorkspace
}

func (s *live) newConnectorObserver(current capabilityport.ProcessReader, workspace clientport.ObservationWorkspace) (*liveObserver, error) {
	guard, err := newGuard(s.connector, s.intent.Seal.Full, current, workspace, s.clock)
	if err != nil {
		return nil, err
	}
	return &liveObserver{s, guard, workspace}, nil
}

func (o *liveObserver) Read(ctx context.Context, request outputCommand) (*process.Reading, error) {
	return o.s.read(ctx, request.Handle, request.window(), o.s.over(o.guard, o.workspace))
}

func observer(t *testing.T, s *live, e *startedExecution) *liveObserver {
	t.Helper()
	o, err := s.newConnectorObserver(connected(s, e), workspaceFixture(s, e))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestConnectorObserveRetainsSelectedChildAcrossIndependentReadLifetime(t *testing.T) {
	s, p, c, original, r := connectorStarted(t)
	intent, origin, child := s.intent, s.connector, s.child
	c.now = intent.Deadline.Add(time.Millisecond)
	selection, access := connectorReadSelectionDouble(c, original)
	// Use the real existing issuer's Admit(Read) with a labelled current admission
	// double, so the new correlation is an admitted READ lease, not a new executor.
	admission := &observationAdmission{binding: access.binding}
	issuer, err := executioncap.New(access, admission, c, connector.ExecutionCeiling{
		Participant: access.p.Clone(),
		Approval:    access.a.Clone(),
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := issuer.Admit(context.Background(), authority.Read)
	if err != nil {
		t.Fatal(err)
	}
	selection.observationAuthority = lease
	workspace := workspaceFixture(s, access)
	o, err := s.newConnectorObserver(selection, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil {
		t.Fatal("execution expiry was reset")
	}
	p.child.afterRead = func() {
		if access.inCallback || original.inCallback {
			t.Fatal("child IO under authority owner")
		}
		gate := s.gate.(*sync.Mutex)
		if !gate.TryLock() {
			t.Fatal("child IO under app gate")
		}
		gate.Unlock()
	}
	workspace.before = func() {
		gate := s.gate.(*sync.Mutex)
		if !gate.TryLock() {
			t.Fatal("physical observation under app gate")
		}
		gate.Unlock()
	}
	out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Running || workspace.calls != 2 || p.child.reads != 1 {
		t.Fatal(out, err)
	}
	if !intent.Same(s.intent) || s.connector != origin || s.child != child ||
		!p.deadline.Equal(intent.Deadline) || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
		t.Fatal("read changed original intent, provenance, child or effects")
	}
	admission.withdrawn = true
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 1 {
		t.Fatal("withdrawn current issuer read the child")
	}
}

func TestConnectorObserveRejectsForeignSelectionWithoutIO(t *testing.T) {
	for _, mode := range []string{"owner", "profile", "computer", "connection", "invalid-host", "unbounded-read"} {
		t.Run(mode, func(t *testing.T) {
			s, p, c, original, _ := connectorStarted(t)
			c.now = s.intent.Deadline
			selection, read := connectorReadSelectionDouble(c, original)
			workspace := workspaceFixture(s, read)
			switch mode {
			case "owner":
				selection.selected.OwnerID = "foreign"
			case "profile":
				selection.selected.Host.ProfileID = "foreign"
			case "computer":
				selection.selected.ComputerID = "foreign"
			case "connection":
				selection.selected.ConnectionID = "another"
			case "invalid-host":
				selection.selected.Host.ConnectorGeneration = 0
			case "unbounded-read":
				read.deadline = c.now.Add(time.Hour)
			}
			if out, err := s.newConnectorObserver(selection, workspace); out != nil || err == nil || workspace.calls != 0 || p.child.reads != 0 {
				t.Fatal("foreign or retrospective selection accepted", out, err)
			}
		})
	}
}

func TestConnectorObserveCurrentDenialsFenceProbeChildAndDisclosure(t *testing.T) {
	for _, mode := range []string{"owner", "computer", "stale-generation", "generation-pair", "root", "physical-root", "cwd", "no-read", "withdrawn", "uncertain", "zero", "twice", "binding-drift", "scope-drift", "deadline-drift", "expired", "denied-during-probe", "denied-during-child", "expired-during-child", "profile-during-child", "generation-during-child", "physical-root-after-child", "late-denial"} {
		t.Run(mode, func(t *testing.T) {
			s, p, c, original, r := connectorStarted(t)
			c.now = s.intent.Deadline
			selection, read := connectorReadSelectionDouble(c, original)
			workspace := workspaceFixture(s, read)
			o, err := s.newConnectorObserver(selection, workspace)
			if err != nil {
				t.Fatal(err)
			}
			wantReads, wantProbes := 0, 0
			switch mode {
			case "owner":
				read.p.Grant.OwnerID = "foreign"
			case "computer":
				read.a.ComputerID = "foreign"
				read.p.Grant.ComputerID = "foreign"
			case "stale-generation":
				read.p.Grant.ComputerGeneration--
				read.a.Generation--
			case "generation-pair":
				read.a.Generation++
			case "root":
				read.a.Workspaces[0].Root = "/workspace"
			case "physical-root":
				workspace.value.RootIdentity.Inode = "3"
				wantProbes = 1
			case "cwd":
				read.p.Grant.Workspaces[0].Root = "/workspace/code/elsewhere"
			case "no-read":
				read.p.Grant.Capabilities = nil
			case "withdrawn":
				read.revoked = true
			case "uncertain":
				read.rawError = errors.New("private shared state uncertain")
			case "zero":
				read.count = -1
			case "twice":
				read.count = 2
			case "binding-drift":
				read.binding.TurnID = "stale-turn"
			case "scope-drift":
				selection.selected.Host.ConnectorGeneration--
			case "deadline-drift":
				read.deadline = read.deadline.Add(time.Second)
			case "expired":
				c.now = read.deadline
			case "denied-during-probe":
				workspace.before = func() { read.revoked = true }
				wantProbes = 1
			case "denied-during-child":
				p.child.afterRead = func() { read.revoked = true }
				wantReads, wantProbes = 1, 1
			case "expired-during-child":
				p.child.afterRead = func() { c.now = read.deadline }
				wantReads, wantProbes = 1, 1
			case "profile-during-child":
				p.child.afterRead = func() { selection.selected.Host.ProfileID = "foreign" }
				wantReads, wantProbes = 1, 1
			case "generation-during-child":
				p.child.afterRead = func() { read.a.Generation++; read.p.Grant.ComputerGeneration++ }
				wantReads, wantProbes = 1, 1
			case "physical-root-after-child":
				p.child.afterRead = func() { workspace.value.RootIdentity.Inode = "replacement" }
				wantReads, wantProbes = 1, 2
			case "late-denial":
				// Model a port that calls inspect, then reports a late owner refusal
				// only during final disclosure; prepared output must not escape.
				selection.observationAuthority = &connectorLateDeniedDouble{startedExecution: read}
				wantReads, wantProbes = 1, 2
			}
			out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
			if out != nil || err == nil || workspace.calls != wantProbes || p.child.reads != wantReads || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
				t.Fatal("denial disclosed/read/replayed", out, err, workspace.calls, p.child.reads)
			}
			if strings.Contains(err.Error(), "private") {
				t.Fatal("private boundary detail leaked")
			}
		})
	}
}

type connectorLateDeniedDouble struct {
	*startedExecution
	calls int
}

func (d *connectorLateDeniedDouble) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	d.calls++
	if err := d.startedExecution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       inspect,
	}); err != nil {
		return err
	}
	if d.calls == 4 {
		return errors.New("private late current-state denial")
	}
	return nil
}

func TestConnectorObserveMissingRetainedChildAndUnknownNeverRearm(t *testing.T) {
	s, p, c, original, r := connectorStarted(t)
	c.now = s.intent.Deadline
	selection, read := connectorReadSelectionDouble(c, original)
	o, err := s.newConnectorObserver(selection, workspaceFixture(s, read))
	if err != nil {
		t.Fatal(err)
	}
	p.child.readError = &domain.NativeFailure{Unknown: true}
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil {
		t.Fatal(out)
	} else {
		unknown(t, err)
	}
	p.child.readError = nil
	code := 0
	p.child.observation = process.Observation{
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
	}
	// A later independently selected READ owner cannot clear shared uncertainty.
	selection.selected.Host.ConnectorGeneration++
	fresh, err := s.newConnectorObserver(selection, workspaceFixture(s, read))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := fresh.Read(context.Background(), outputCommand{Handle: "owned-child"}); err != nil || out.State != process.Unknown {
		t.Fatal("unknown upgraded", out, err)
	}
	// A new service with original constructor provenance still has no retained child.
	cold, err := opened("operation", s.connector, original, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	coldRead, err := cold.newConnectorObserver(selection, workspaceFixture(s, read))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := coldRead.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil {
		t.Fatal("cold service restored a child")
	}
	if p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
		t.Fatal("observation rearmed an effect")
	}
}

func TestObserverOperationsBindTheOriginalChildOnce(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	connected, read := connectorReadSelectionDouble(f.clock, f.lease.startedExecution)
	out, err := f.s.newConnectorObserver(connected, workspaceFixture(f.s, read))
	if err != nil || out == nil {
		t.Fatal("connector observer not bound", err)
	}
	if out, err := f.s.newConnectorObserver(nil, nil); out != nil || err == nil {
		t.Fatal("connector observer bound without a selection", err)
	}
}

func TestFinalDisclosureRevocationAndMalformedOffsets(t *testing.T) {
	s, _, e, _, p := setup(t)
	start(t, s)
	p.child.observation.Stdout = []byte("abc")
	p.child.observation.StdoutBytes = 3
	p.child.observation.StdoutNext = 3
	p.child.afterRead = func() { e.revoked = true }
	out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err == nil || out != nil {
		t.Fatal("disclosed after revoke")
	}
	e.revoked = false
	p.child.afterRead = nil
	p.child.observation.StdoutNext = 4
	out, err = s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if out != nil {
		t.Fatal("malformed bytes disclosed")
	}
	unknown(t, err)
}

func TestOwningHandleCannotDriftOrSelectReplacement(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	p.child.handle = "replacement"
	if out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 0 {
		t.Fatal("drifting producer was read")
	}
	if out, err := s.Stop(context.Background(), "replacement"); out != "" || err == nil || p.child.cancels != 0 {
		t.Fatal("body selected replacement")
	}
	if out, err := s.Dispatch(context.Background()); out != "" || err == nil || p.calls != 1 {
		t.Fatal("start reselected owning handle")
	}
	p.child.handle = "owned-child"
	if out, err := s.Dispatch(context.Background()); out != "" || err == nil {
		t.Fatal("handle drift unknown was cleared")
	}
}

func TestRootWaitIsNotCohortTerminal(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	code := 0
	p.child.observation = process.Observation{
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupUnverified,
		OutputDrained:     true,
	}
	out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Unknown || !out.Observation.Waited {
		t.Fatalf("false terminal: %v %v", out, err)
	}
	p.child.observation.DescendantCleanup = process.CleanupConfirmed
	out, err = s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Unknown {
		t.Fatal("cleared unknown using later positive")
	}
}

func TestQualifiedBoundaryDoubleCanSupplyTerminalFacts(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	code := 0
	p.child.observation = process.Observation{
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
	}
	out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Terminal {
		t.Fatal(out, err)
	}
	// A parser positive only. The real direct producer never supplies cohort proof.
}

func TestRootExitWithIncompleteOutputCannotBeTerminal(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	code := 0
	p.child.observation = process.Observation{
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
	}
	out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Unknown {
		t.Fatal("unqualified output drain became terminal")
	}
}

func TestRetainedReadAfterExecutionExpiryPreservesIntentAndZeroNewEffects(t *testing.T) {
	s, c, original, r, p := setup(t)
	start(t, s)
	intent := s.intent
	c.now = intent.Deadline.Add(time.Millisecond)
	if out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"}); err == nil || out != nil || p.child.reads != 0 {
		t.Fatal("legacy read did not expire", out, err)
	}
	read := readAuthority(c, original)
	p.child.e = read // Child IO must remain outside the fresh READ gate too.
	p.child.observation.Stdout = []byte("retained")
	p.child.observation.StdoutBytes = 8
	p.child.observation.StdoutNext = 8
	o := observer(t, s, read)
	workspace := o.workspace.(*observedWorkspace)
	for i := 0; i < 2; i++ {
		out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
		if err != nil || out.State != process.Running || string(out.Observation.Stdout) != "retained" {
			t.Fatal(out, err)
		}
		out.Observation.Stdout[0] = 'X'
	}
	if _, err := s.Dispatch(context.Background()); err == nil {
		t.Fatal("READ renewed start disclosure")
	}
	if !intent.Same(s.intent) || !p.deadline.Equal(intent.Deadline) || r.calls != 1 || p.calls != 1 || p.child.cancels != 0 || p.child.reads != 2 || s.lease.(*connectorExecution).Execution != original {
		t.Fatal("observation changed original identity or produced effects")
	}
	if workspace.calls != 4 {
		t.Fatal("physical workspace was not rechecked around each child read")
	}
	c.now = read.deadline
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); err == nil || out != nil || p.child.reads != 2 {
		t.Fatal("READ lifetime did not expire", out, err)
	}
}

func TestRetainedReadRefusesCrossedSelectionAndHandle(t *testing.T) {
	for _, field := range []string{"owner"} {
		t.Run(field, func(t *testing.T) {
			s, c, original, r, p := setup(t)
			start(t, s)
			c.now = original.deadline
			read := readAuthority(c, original)
			read.binding.OwnerID = "other"
			if out, err := s.newConnectorObserver(connected(s, read), workspaceFixture(s, read)); err == nil || out != nil || p.child.reads != 0 || p.calls != 1 || r.calls != 1 {
				t.Fatal("crossed binding selected retained process", out, err)
			}
		})
	}
	s, c, original, _, p := setup(t)
	start(t, s)
	c.now = original.deadline
	o := observer(t, s, readAuthority(c, original))
	if out, err := o.Read(context.Background(), outputCommand{Handle: "foreign-child"}); err == nil || out != nil || p.child.reads != 0 {
		t.Fatal("body selected another child", out, err)
	}
	p.child.handle = "replacement"
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 0 {
		t.Fatal("drifting handle read", out, err)
	}
	p.child.handle = "owned-child"
	out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Unknown {
		t.Fatal("handle drift uncertainty cleared", out, err)
	}
}

func TestRetainedReadRechecksAuthorityBeforeReadAndAfterObservation(t *testing.T) {
	changes := map[string]func(*startedExecution){
		"withdrawal":         func(e *startedExecution) { e.revoked = true },
		"read-grant":         func(e *startedExecution) { e.p.Grant.Capabilities = nil },
		"read-approval":      func(e *startedExecution) { e.a.Capabilities = nil },
		"grant-expiry":       func(e *startedExecution) { e.p.Grant.ExpiresAt = e.deadline.Add(-authority.OrdinaryExecutionLifetime) },
		"approval-expiry":    func(e *startedExecution) { e.a.ExpiresAt = e.deadline.Add(-authority.OrdinaryExecutionLifetime) },
		"owner":              func(e *startedExecution) { e.p.Grant.OwnerID = "other"; e.a.OwnerID = "other" },
		"approval-owner":     func(e *startedExecution) { e.a.OwnerID = "other" },
		"task":               func(e *startedExecution) { e.p.Grant.TaskID = "other" },
		"session":            func(e *startedExecution) { e.p.Grant.SessionID = "other" },
		"epoch":              func(e *startedExecution) { e.p.Grant.TaskEpoch++ },
		"participant":        func(e *startedExecution) { e.p.ParticipantID = "other" },
		"generation":         func(e *startedExecution) { e.a.Generation++ },
		"computer":           func(e *startedExecution) { e.a.ComputerID = "other" },
		"workspace-grant":    func(e *startedExecution) { e.p.Grant.Workspaces[0].WorkspaceID = "other" },
		"workspace-approval": func(e *startedExecution) { e.a.Workspaces[0].WorkspaceID = "other" },
		"root":               func(e *startedExecution) { e.a.Workspaces[0].Root = "/workspace" },
		"path-exclusion": func(e *startedExecution) {
			e.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "code", Path: "/workspace/code"}}
		},
		"binding-drift":  func(e *startedExecution) { e.binding.TurnID = "other" },
		"deadline-drift": func(e *startedExecution) { e.deadline = e.deadline.Add(time.Hour) },
	}
	for name, change := range changes {
		for _, phase := range []string{"before", "during"} {
			t.Run(name+"/"+phase, func(t *testing.T) {
				s, c, original, r, p := setup(t)
				start(t, s)
				intent := s.intent
				c.now = original.deadline
				read := readAuthority(c, original)
				p.child.e = read
				o := observer(t, s, read)
				if phase == "before" {
					change(read)
				} else {
					p.child.afterRead = func() { change(read) }
				}
				out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
				wantReads := 0
				if phase == "during" {
					wantReads = 1
				}
				if out != nil || err == nil || p.child.reads != wantReads || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 || !intent.Same(s.intent) {
					t.Fatal("stale or crossed READ authority disclosed/acted", out, err)
				}
			})
		}
	}
}

func TestRetainedReadUnknownAndCancelFencesRemainSticky(t *testing.T) {
	for _, mode := range []string{"read-error", "malformed", "cleanup", "drain", "cancel-error"} {
		t.Run(mode, func(t *testing.T) {
			s, c, original, r, p := setup(t)
			start(t, s)
			c.now = original.deadline
			read := readAuthority(c, original)
			o := observer(t, s, read)
			code := 0
			terminal := process.Observation{
				Root:              process.RootExited,
				Waited:            true,
				ExitCode:          &code,
				GroupCleanup:      process.CleanupConfirmed,
				DescendantCleanup: process.CleanupConfirmed,
				OutputDrained:     true,
			}
			p.child.observation = terminal
			switch mode {
			case "read-error":
				p.child.readError = errors.New("synthetic lost read acknowledgement")
			case "malformed":
				p.child.observation.StdoutNext = 1
			case "cleanup":
				p.child.observation.DescendantCleanup = process.CleanupUnverified
			case "drain":
				p.child.observation.OutputDrained = false
			case "cancel-error":
				p.child.cancelError = errors.New("synthetic lost cancel acknowledgement")
				_, err := s.Stop(context.Background(), "owned-child")
				unknown(t, err)
			}
			out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
			if mode == "read-error" || mode == "malformed" {
				unknown(t, err)
				if out != nil {
					t.Fatal("bad observation disclosed")
				}
			} else if err != nil || out.State != process.Unknown {
				t.Fatal(out, err)
			}
			p.child.readError = nil
			p.child.observation = terminal
			// A later ordinary authority and positive observation cannot erase
			// the SAME retained service's earlier irreversible uncertainty.
			c.now = read.deadline
			o = observer(t, s, readAuthority(c, original))
			out, err = o.Read(context.Background(), outputCommand{Handle: "owned-child"})
			if err != nil || out.State != process.Unknown || s.terminal || p.calls != 1 || r.calls != 1 {
				t.Fatal("retained unknown upgraded", out, err)
			}
			if mode == "cancel-error" {
				s.Stop(context.Background(), "owned-child")
				if p.child.cancels != 1 {
					t.Fatal("cancel fence replayed")
				}
			}
		})
	}
}

func TestObserverSelectionIsBoundedAndHasOnlyRead(t *testing.T) {
	s, c, original, _, _ := setup(t)
	if out, err := s.newConnectorObserver(nil, workspaceFixture(s, original)); out != nil || err == nil {
		t.Fatal("nil authority accepted")
	}
	if out, err := s.newConnectorObserver(connected(s, original), nil); out != nil || err == nil {
		t.Fatal("nil physical workspace selected")
	}
	for _, mode := range []string{"expired", "extended"} {
		read := readAuthority(c, original)
		if mode == "expired" {
			read.deadline = c.now
		} else {
			read.deadline = read.deadline.Add(time.Millisecond)
		}
		if out, err := s.newConnectorObserver(connected(s, read), workspaceFixture(s, read)); out != nil || err == nil {
			t.Fatal("non-ordinary READ lifetime accepted", mode)
		}
	}
	o := observer(t, s, readAuthority(c, original))
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil {
		t.Fatal("observer cold-restored a child")
	}
}

type observationAdmission struct {
	binding   authority.Binding
	withdrawn bool
}

func (a *observationAdmission) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	if a.withdrawn {
		return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	b := a.binding
	return inspect(&b)
}

func TestRetainedReadUsesExistingIssuerWithoutRenewingProcessLease(t *testing.T) {
	_, c, access, r, p := setup(t)
	access.p.Grant.Capabilities = []authority.Capability{authority.Shell, authority.Read}
	access.a.Capabilities = []authority.Capability{authority.Shell, authority.Read}
	admission := &observationAdmission{binding: access.binding}
	issuer, err := executioncap.New(access, admission, c, connector.ExecutionCeiling{
		Participant: access.p.Clone(),
		Approval:    access.a.Clone(),
	})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := issuer.Admit(context.Background(), authority.Shell)
	if err != nil {
		t.Fatal(err)
	}
	s, err := opened("operation", connectorScopeDouble(), initial, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	start(t, s)
	intent := s.intent
	c.now = initial.Deadline().Add(time.Millisecond)
	if out, err := s.output(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil {
		t.Fatal("original execution lease still disclosed", out, err)
	}
	read, err := issuer.Admit(context.Background(), authority.Read)
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.newConnectorObserver(connected(s, read), workspaceFixture(s, access))
	if err != nil {
		t.Fatal(err)
	}
	// Positive terminal facts are supplied only by the pure child fixture.
	code := 0
	p.child.observation = process.Observation{
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
	}
	out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
	if err != nil || out.State != process.Terminal || !s.terminal || !intent.Same(s.intent) || s.lease.(*connectorExecution).Execution != initial || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
		t.Fatal("fresh READ replaced original execution", out, err)
	}
	out.Observation.ExitCode = nil
	p.child.afterRead = func() { admission.withdrawn = true }
	if out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"}); out != nil || err == nil || p.calls != 1 || r.calls != 1 {
		t.Fatal("issuer withdrawal failed to fence retained disclosure", out, err)
	}
}
