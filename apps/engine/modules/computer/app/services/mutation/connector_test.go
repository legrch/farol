package mutation

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// All effects below use the existing injected execution fixture. No disk,
// process, provider, live policy or connector route is qualified by these tests.
type connectorFixture struct {
	executionFixture
	connector *ConnectorService
	selection ConnectorSelection
	request   ConnectorCommand
}

func newConnectorFixture(t *testing.T) connectorFixture {
	t.Helper()
	f := newExecutionFixture(t)
	selection := ConnectorSelection{
		ConnectorOwner:     ConnectorOwner{OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"},
		ComputerGeneration: 7,
		Origin: state.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 2,
			SessionID: f.request.SessionID, TaskID: f.request.TaskID, TaskEpoch: f.request.TaskEpoch, ParticipantID: f.request.ParticipantID,
			TurnID: f.request.TurnID, CallID: f.request.CallID, Generation: f.request.Generation, Operation: state.WriteKind},
	}
	connector, err := NewForConnectorExecution(selection, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	return connectorFixture{f, connector, selection, ConnectorCommand{WorkspaceID: f.request.WorkspaceID, Operation: f.request.Operation}}
}

// The new trusted current-read port needs a value-only stub. Its guard uses
// the fixture's inside flag to catch journal/native calls inside callbacks.
type connectorCurrentGuard struct {
	t     *testing.T
	lease *testLease
	owner ConnectorOwner
	calls int
	hook  func(int, func() error) error
}

func (g *connectorCurrentGuard) WithMutationObservation(_ context.Context, id state.Identity, workspace, path string, inspect func() error) error {
	g.t.Helper()
	if id != g.owner.identity() || workspace != "work" || path != "note.md" {
		g.t.Fatalf("current read guard received wrong identity/target: %#v %q %q", id, workspace, path)
	}
	g.calls++
	g.lease.inside = true
	defer func() { g.lease.inside = false }()
	if g.hook != nil {
		return g.hook(g.calls, inspect)
	}
	return inspect()
}

func (f connectorFixture) current(t *testing.T) *connectorCurrentGuard {
	return &connectorCurrentGuard{t: t, lease: f.lease, owner: f.selection.ConnectorOwner}
}

func connectorPreparedRecord(t *testing.T, f connectorFixture) *state.State {
	t.Helper()
	b := state.Binding{Identity: f.selection.identity(), ComputerGeneration: f.selection.ComputerGeneration,
		WorkspaceID: "work", RelativePath: "note.md", Connector: f.selection.Origin, RequestDigest: strings.Repeat("a", 64)}
	s, err := state.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func connectorCompletedRecord(t *testing.T, f connectorFixture) *state.State {
	t.Helper()
	s, err := connectorPreparedRecord(t, f).Complete(state.Receipt{Operation: state.WriteKind, RelativePath: "note.md", Bytes: 3, AfterSHA256: writtenHash})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (removeTestDigest) RequestSize(client.MutationDigestInput) (int, error) { return 0, nil }

func (removeTestDigest) Digest(client.MutationDigestInput) (string, error) {
	return strings.Repeat("a", 64), nil
}

func TestConnectorMutationConstructorMismatch(t *testing.T) {
	for name, change := range map[string]func(*ConnectorSelection){
		"owner":       func(s *ConnectorSelection) { s.OwnerID = "other" },
		"session":     func(s *ConnectorSelection) { s.Origin.SessionID = "other" },
		"task":        func(s *ConnectorSelection) { s.Origin.TaskID = "other" },
		"epoch":       func(s *ConnectorSelection) { s.Origin.TaskEpoch++ },
		"participant": func(s *ConnectorSelection) { s.Origin.ParticipantID = "other" },
		"turn":        func(s *ConnectorSelection) { s.Origin.TurnID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newConnectorFixture(t)
			s := f.selection
			change(&s)
			out, err := NewForConnectorExecution(s, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if out != nil {
				t.Fatal("mismatched constructor returned a service")
			}
			requireCode(t, err, "AUTHORITY_TASK_MISMATCH")
			if f.lease.calls != 0 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("constructor had effects")
			}
		})
	}
	f := newConnectorFixture(t)
	if out, err := NewForConnectorExecution(f.selection, nil, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock); out != nil || err == nil {
		t.Fatal("missing lease accepted")
	}
	if out, err := NewConnectorObserver(f.selection.ConnectorOwner, f.store, nil); out != nil || err == nil {
		t.Fatal("missing trusted current read guard accepted")
	}
	if out, err := f.connector.Observer(nil); out != nil || err == nil {
		t.Fatal("retained observer accepted missing guard")
	}
}

func (l connectorRejectedSnapshotLease) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	l.calls++
	l.inside = true
	defer func() { l.inside = false }()
	p, a := l.p.Clone(), l.a.Clone()
	invalidApproval := a.Clone()
	invalidApproval.Generation++
	_ = inspect(port.AccessSnapshot{Participant: &p, Approval: &invalidApproval})
	if l.validSecond {
		_ = inspect(port.AccessSnapshot{Participant: &p, Approval: &a})
	}
	return nil // Deliberately swallow every callback error.
}

func TestConnectorObservationFinalFenceWinsAfterDiskLoad(t *testing.T) {
	for _, mode := range []string{"pending", "lost-admit", "memory-only"} {
		t.Run(mode, func(t *testing.T) {
			f := newConnectorFixture(t)
			f.store.record = connectorCompletedRecord(t, f)
			guard := f.current(t)
			// Inject a concurrent engine state change after Load, before disclosure.
			// This qualifies policy ordering, not actual runtime concurrency.
			guard.hook = func(call int, inspect func() error) error {
				if call == 2 {
					e := f.connector.engine
					e.gate.Lock()
					e.attempt.Begin(f.store.record.Binding())
					switch mode {
					case "lost-admit":
						e.attempt.Finish(nil, "", unknown("operation-store"))
					case "memory-only":
						e.attempt.Finish(connectorCompletedRecord(t, f), "memory_only", nil)
					}
					e.gate.Unlock()
				}
				return inspect()
			}
			observer, err := f.connector.Observer(guard)
			if err != nil {
				t.Fatal(err)
			}
			out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if mode == "memory-only" {
				if err != nil || out == nil || out.Publication != "memory_only" || out.Origin != f.selection.Origin {
					t.Fatalf("final cache lost to loaded disk: %#v %v", out, err)
				}
			} else {
				if out != nil {
					t.Fatal("final fence disclosed loaded disk")
				}
				want := "COMPUTER_MUTATION_IN_PROGRESS"
				if mode == "lost-admit" {
					want = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
				}
				requireCode(t, err, want)
			}
			if guard.calls != 2 || f.store.loads != 1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("final fence observation had effects")
			}
		})
	}
}

func TestConnectorObservationPreparedMissingCorruptAndCrossedRecords(t *testing.T) {
	for _, mode := range []string{"prepared", "missing", "corrupt", "owner", "profile", "computer", "operation", "workspace", "path"} {
		t.Run(mode, func(t *testing.T) {
			f := newConnectorFixture(t)
			prepared := connectorPreparedRecord(t, f)
			f.store.record = prepared
			want := "COMPUTER_MUTATION_OPERATION_CONFLICT"
			switch mode {
			case "prepared":
				want = ""
			case "missing":
				f.store.record = nil
				want = "COMPUTER_MUTATION_OPERATION_NOT_FOUND"
			case "corrupt":
				f.store.record = &state.State{}
				want = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
			default:
				b := prepared.Binding()
				switch mode {
				case "owner":
					b.Identity.OwnerID = "other"
				case "profile":
					b.Identity.ProfileID = "other"
				case "computer":
					b.Identity.ComputerID = "other"
				case "operation":
					b.Identity.OperationID = "other"
				case "workspace":
					b.WorkspaceID = "other"
				case "path":
					b.RelativePath = "other.md"
				}
				var err error
				f.store.record, err = state.NewPrepared(b)
				if err != nil {
					t.Fatal(err)
				}
			}
			guard := f.current(t)
			observer, err := NewConnectorObserver(f.selection.ConnectorOwner, f.store, guard)
			if err != nil {
				t.Fatal(err)
			}
			out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if want == "" {
				if err != nil || out == nil || out.Phase != "outcome_unknown" || out.Publication != "durable" || out.Receipt != nil || out.Failure == nil || out.Failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || out.Origin != f.selection.Origin || f.store.record.Phase() != state.Prepared {
					t.Fatalf("prepared became execution permission/tombstone: %#v %v", out, err)
				}
			} else {
				if out != nil {
					t.Fatal("invalid record disclosed")
				}
				requireCode(t, err, want)
			}
			if guard.calls != 2 || f.store.loads != 1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("cold observation changed record or executed")
			}
		})
	}
	f := newConnectorFixture(t)
	guard := f.current(t)
	observer, err := f.connector.Observer(guard)
	if err != nil {
		t.Fatal(err)
	}
	out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "../escape"})
	if out != nil {
		t.Fatal("invalid path disclosed")
	}
	requireCode(t, err, "COMPUTER_INVALID_REQUEST")
	if guard.calls != 0 || f.store.loads != 0 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("invalid path reached guard or journal")
	}
}
