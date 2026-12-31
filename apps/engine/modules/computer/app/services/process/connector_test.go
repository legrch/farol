package process

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	executionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// All authorities, physical observations, reservations and children in this
// file are labelled in-memory doubles. No native IO/qualification, spawned
// process, signals, provider or durable repository is exercised.
type connectorReadDouble struct {
	observationAuthority
	selected processdomain.ReadScope
}

func (d *connectorReadDouble) ConnectorScope() processdomain.ReadScope { return d.selected }

func connectorScopeDouble() processdomain.ConnectorScope {
	return processdomain.ConnectorScope{ConnectionID: "configured", Host: connector.Host{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 2},
		OwnerID: "owner", ComputerID: "computer", CallID: "original-call", ComputerGeneration: 4, Generation: 7}
}

func connectorStarted(t *testing.T) (*Service, *prepared, *clock, *execution, *reservation) {
	t.Helper()
	_, c, original, r, p := setup(t)
	scope := connectorScopeDouble()
	s, err := NewForConnector("operation", scope, original, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	// Constructor copied original correlation before any effect.
	scope.Host.ProfileID = "caller-replacement"
	if s.connector.Host.ProfileID != "profile" || p.calls != 0 || r.calls != 0 {
		t.Fatal("constructor did IO or retained mutable input")
	}
	start(t, s)
	return s, p, c, original, r
}

func connectorReadSelectionDouble(c *clock, original *execution) (*connectorReadDouble, *execution) {
	read := readAuthority(c, original)
	read.binding.SessionID = "reconnected-session"
	read.binding.TaskID = "reconnected-work"
	read.binding.TaskEpoch++
	read.binding.ParticipantID = "reconnected-participant"
	read.binding.TurnID = "reconnected-turn"
	read.p.ParticipantID = read.binding.ParticipantID
	read.p.Grant.Identity = read.binding.Identity
	read.p.Grant.AuthorityID = "reconnected-admission"
	read.p.Grant.ComputerGeneration = 9
	read.a.Generation = 9
	host := connectorScopeDouble().Host
	host.BackendGeneration = "later-backend"
	host.BuildID = "later-build"
	host.RuntimeID = "later-runtime"
	host.LaunchDigest = strings.Repeat("c", 64)
	host.ConnectorGeneration = 12
	return &connectorReadDouble{observationAuthority: read, selected: processdomain.ReadScope{ConnectionID: "configured", Host: host, OwnerID: "owner", ComputerID: "computer", ComputerGeneration: 9}}, read
}

func TestConnectorObserveRetainsSelectedChildAcrossIndependentReadLifetime(t *testing.T) {
	s, p, c, original, r := connectorStarted(t)
	intent, origin, child := s.intent, *s.connector, s.child
	c.now = intent.Deadline.Add(time.Millisecond)
	selection, access := connectorReadSelectionDouble(c, original)
	// Use the real existing issuer's Admit(Read) with a labelled current admission
	// double, so the new correlation is an admitted READ lease, not a new executor.
	admission := &observationAdmission{binding: access.binding}
	issuer, err := executionsvc.New(access, admission, c, connector.ExecutionCeiling{Participant: access.p.Clone(), Approval: access.a.Clone()})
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
	if out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil || err == nil {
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
	out, err := o.Read(context.Background(), OutputCommand{Handle: "owned-child"})
	if err != nil || out.State != processdomain.Running || workspace.calls != 2 || p.child.reads != 1 {
		t.Fatal(out, err)
	}
	if !intent.Same(s.intent) || *s.connector != origin || s.child != child ||
		!p.deadline.Equal(intent.Deadline) || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
		t.Fatal("read changed original intent, provenance, child or effects")
	}
	shape := reflect.TypeOf(o)
	if shape.NumMethod() != 1 || shape.Method(0).Name != "Read" {
		t.Fatal("observer exposes effects")
	}
	admission.withdrawn = true
	if out, err := o.Read(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 1 {
		t.Fatal("withdrawn current issuer read the child")
	}
}

func TestConnectorObserveRejectsForeignSelectionWithoutIO(t *testing.T) {
	for _, mode := range []string{"owner", "profile", "computer", "connection", "missing-original", "invalid-host", "unbounded-read"} {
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
			case "missing-original":
				s, _, _, _, _ = setup(t)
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
				selection.observationAuthority = &connectorLateDeniedDouble{execution: read}
				wantReads, wantProbes = 1, 2
			}
			out, err := o.Read(context.Background(), OutputCommand{Handle: "owned-child"})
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
	*execution
	calls int
}

func (d *connectorLateDeniedDouble) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	d.calls++
	if err := d.execution.WithSnapshot(ctx, id, inspect); err != nil {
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
	p.child.readError = &processdomain.NativeFailure{Unknown: true}
	if out, err := o.Read(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil {
		t.Fatal(out)
	} else {
		unknown(t, err)
	}
	p.child.readError = nil
	code := 0
	p.child.observation = processdomain.Observation{Root: processdomain.RootExited, Waited: true, ExitCode: &code, GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupConfirmed, OutputDrained: true}
	// A later independently selected READ owner cannot clear shared uncertainty.
	selection.selected.Host.ConnectorGeneration++
	fresh, err := s.newConnectorObserver(selection, workspaceFixture(s, read))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := fresh.Read(context.Background(), OutputCommand{Handle: "owned-child"}); err != nil || out.State != processdomain.Unknown {
		t.Fatal("unknown upgraded", out, err)
	}
	// A new service with original constructor provenance still has no retained child.
	cold, err := NewForConnector("operation", *s.connector, original, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	coldRead, err := cold.newConnectorObserver(selection, workspaceFixture(s, read))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := coldRead.Read(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil || err == nil {
		t.Fatal("cold service restored a child")
	}
	if p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
		t.Fatal("observation rearmed an effect")
	}
}

func TestConnectorConstructorBindsOriginalComputerBeforeEffects(t *testing.T) {
	for _, mode := range []string{"owner", "computer", "generation", "invalid-scope"} {
		t.Run(mode, func(t *testing.T) {
			_, c, original, r, p := setup(t)
			selected := connectorScopeDouble()
			switch mode {
			case "owner":
				selected.OwnerID = "foreign"
			case "computer":
				original.p.Grant.ComputerID = "foreign"
				original.a.ComputerID = "foreign"
			case "generation":
				original.p.Grant.ComputerGeneration++
				original.a.Generation++
			case "invalid-scope":
				selected.Host.LaunchDigest = "bad"
			}
			s, err := NewForConnector("operation", selected, original, p, r, &sync.Mutex{}, c)
			if err == nil {
				_, err = s.Dispatch(context.Background(), DispatchCommand{"operation"})
			}
			if err == nil || p.calls != 0 || r.calls != 0 {
				t.Fatal("crossed original selection reached an effect")
			}
		})
	}
}

func TestObserverOperationsBindTheOriginalChildOnce(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	connected, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
	out, err := f.s.newConnectorObserver(connected, workspaceFixture(f.s, read))
	if err != nil || out == nil {
		t.Fatal("connector observer not bound", err)
	}
	if out, err := (*Service)(nil).newConnectorObserver(connected, workspaceFixture(f.s, read)); out != nil || err == nil {
		t.Fatal("connector observer bound without its original child")
	}
	if out, err := f.s.newConnectorObserver(nil, nil); out != nil || err == nil {
		t.Fatal("connector observer bound without a selection", err)
	}
}

type observedFake struct {
	client.ObservationWorkspace
	original client.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original client.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(processdomain.Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
