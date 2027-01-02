package process

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// A Start that failed after it was entered leaves a finished record whose
// collector has not settled it yet. A read in that window reaches the engine
// and is refused; after the collector records its uncertainty the same read
// is unknown.
func TestReadBeforeAndAfterCollectorSettlesAFailedStart(t *testing.T) {
	// suspected defect D1: refused before settlement, unknown after; not fixed (R8)
	h := newConnectorHarness(t)
	workspace := commandfixture.WorkspaceOf(h.owned.Launch.Seal(), h.owned.Lease.Execution)
	child := holding(t, h.owned.S)
	// The engine's Dispatch is entered and its reservation ACK is lost.
	h.owned.R.Err = errors.New("lost reservation ACK")
	p, started := h.run(t, "operation", false, child, workspace)
	if f := commandfixture.FailureOf(t, started); f.Code != "PROCESS_RESERVATION_UNKNOWN" || !f.Unknown || h.owned.R.Calls != 1 {
		t.Fatal("start did not end uncertain", f)
	}
	if r := h.l.Records["operation"]; r.Pending || r.Settled || commandfixture.FailureOf(t, r.Failure).Code != "PROCESS_RESERVATION_UNKNOWN" {
		t.Fatal("record was not finished with the uncertain start", r)
	}
	query := ReadQuery{
		OperationID: "operation",
		Handle:      "owned-child",
	}
	_, err := For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := commandfixture.FailureOf(t, err); f.Code != "PROCESS_HANDLE_MISMATCH" || f.Unknown {
		t.Fatal("read before settlement changed", f)
	}
	child.verdict <- errors.New("collector lost")
	<-p.CollectionDone()
	_, err = For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := commandfixture.FailureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("read after settlement changed", f)
	}
}

func TestReadRefusesBeforeReachingTheEngine(t *testing.T) {
	for name, tc := range map[string]struct {
		stage   func(t *testing.T, h *connectorHarness)
		code    string
		unknown bool
	}{
		"other-kind": {func(_ *testing.T, h *connectorHarness) { h.stage("operation", nil, true) }, "PROCESS_HANDLE_MISMATCH", false},
		"pending": {func(t *testing.T, h *connectorHarness) {
			h.admit(t, "operation", "participant", false)
		}, "PROCESS_OUTCOME_UNKNOWN", true},
		"no-engine": {func(t *testing.T, h *connectorHarness) {
			h.admit(t, "operation", "participant", false).Refuse(errors.New("refused before the start"))
		}, "PROCESS_UNAVAILABLE", false},
		"cancel-lost": {func(t *testing.T, h *connectorHarness) {
			workspace := commandfixture.WorkspaceOf(h.owned.Launch.Seal(), h.owned.Lease.Execution)
			if _, err := h.run(t, "operation", false, holding(t, h.owned.S), workspace); err != nil {
				t.Fatal(err)
			}
			control, err := h.commands.Control(capabilityport.ControlParams{
				Operation: "operation",
				Handle:    "owned-child",
				Slot:      h.slot,
			})
			if err != nil {
				t.Fatal(err)
			}
			control.End(true)
		}, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		h := newConnectorHarness(t)
		tc.stage(t, h)
		_, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{
			OperationID: "operation",
			Handle:      "h",
		})
		if f := commandfixture.FailureOf(t, err); f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
	}
	h := newConnectorHarness(t)
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "bad id"}); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("invalid operation read")
	}
	h.slot.AdmitFn = func() error { return errors.New("withdrawn") }
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation"}); err == nil || err.Error() != "withdrawn" {
		t.Fatal("admission error was not kept", err)
	}
}

func TestARestedRecordIsReadFromTheJournal(t *testing.T) {
	h := newConnectorHarness(t)
	stored := &commandfixture.Stored{}
	h.journal = stored
	h.d.Observe = observeStub(func(process.Seal) (clientport.ObservationWorkspace, error) { return nil, errors.New("unused") })
	h.l.Records["operation"] = &commandfixture.Record[*commandcap.Attempt]{
		Settled: true,
		Rested:  true,
	}
	c := New(h.d)
	_, err := For(c, h.slot, nil).Read(context.Background(), ReadQuery{
		OperationID: "operation",
		Handle:      "h",
	})
	if f := commandfixture.FailureOf(t, err); f.Code != "PROCESS_RESULT_UNAVAILABLE" || len(stored.Loads) != 1 {
		t.Fatal("the journal was not asked", f, stored.Loads)
	}
	// A read that held the original while its record left memory stays good;
	// another owner in its place does not.
	live := newConnectorHarness(t)
	if _, err := live.run(t, "operation", false, holding(t, live.owned.S), commandfixture.WorkspaceOf(live.owned.Launch.Seal(), live.owned.Lease.Execution)); err != nil {
		t.Fatal(err)
	}
	lease, err := For(live.c, live.slot, nil).lease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	read, err := live.commands.FindCommand(capabilityport.FindCommandParams{
		Operation: "operation",
		Reader:    lease,
	})
	if err != nil {
		t.Fatal(err)
	}
	live.l.With(func(repoport.LedgerHeld[*commandcap.Attempt]) {
		live.l.Records["operation"] = &commandfixture.Record[*commandcap.Attempt]{
			Settled: true,
			Rested:  true,
		}
	})
	if err := read.Reader.Check(context.Background()); err != nil {
		t.Fatal("resting broke a read", err)
	}
	live.l.With(func(repoport.LedgerHeld[*commandcap.Attempt]) { delete(live.l.Records, "operation") })
	live.admit(t, "operation", "participant", false).Refuse(errors.New("another owner"))
	if f := commandfixture.FailureOf(t, read.Reader.Check(context.Background())); f.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("another owner passed", f)
	}
}

func TestColdReadClassifiesTheStoredResult(t *testing.T) {
	h := newConnectorHarness(t)
	lease, err := For(h.c, h.slot, nil).lease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	query := ReadQuery{
		OperationID: "operation",
		Handle:      "h",
	}
	// missing is the look at the ledger while this root holds no record.
	missing := func() *capabilityport.FindCommandResult {
		t.Helper()
		found, err := h.commands.FindCommand(capabilityport.FindCommandParams{
			Operation: "operation",
			Reader:    lease,
		})
		if err != nil || !found.Missing {
			t.Fatal(found, err)
		}
		return found
	}
	if _, err := h.c.cold(context.Background(), lease, query, missing()); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cold read without an observer")
	}
	h.d.Observe = observeStub(func(process.Seal) (clientport.ObservationWorkspace, error) { return nil, errors.New("replaced") })
	stored := &commandfixture.Stored{}
	h.journal = stored
	found := missing()
	if _, err := New(h.d).cold(context.Background(), lease, query, found); commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("absent stored result")
	}
	stored.Err = errors.New("disk")
	if f := commandfixture.FailureOf(t, func() error { _, err := New(h.d).cold(context.Background(), lease, query, found); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("unreadable stored result")
	}
	if len(stored.Loads) != 2 || stored.Loads[0] != (mutation.Identity{
		Scope:       mutation.ScopeConnector,
		OperationID: "operation",
		OwnerID:     "owner",
		ProfileID:   "profile",
		ComputerID:  "computer",
	}) {
		t.Fatal("stored lookup crossed its identity", stored.Loads)
	}
	// Any original owner beats cold disk bytes.
	h.admit(t, "operation", "participant", false).Refuse(errors.New("an original owner"))
	if f := commandfixture.FailureOf(t, func() error { _, err := New(h.d).cold(context.Background(), lease, query, found); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(stored.Loads) != 2 {
		t.Fatal("cold read passed a retained owner")
	}
}

func TestColdLegacyResultIsPrivateToChatGPT(t *testing.T) {
	h := newConnectorHarness(t)
	result := storedResult()
	h.journal = &commandfixture.Stored{Result: &result}
	h.d.Observe = observeStub(func(process.Seal) (clientport.ObservationWorkspace, error) {
		t.Fatal("opened a foreign workspace")
		return nil, nil
	})
	h.slot.Connection = "other"
	_, err := For(New(h.d), h.slot, nil).Read(t.Context(), ReadQuery{
		OperationID: result.Intent.OperationID,
		Handle:      result.Observation.Handle,
	})
	if commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal(err)
	}
}

// storedResult is one completed command of the original connector.
func storedResult() process.Completion {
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
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	code := 4
	return process.Completion{Scope: commandfixture.Scope(),
		Intent: process.Intent{
			OperationID: "original-operation",
			Binding:     binding,
			Deadline:    time.UnixMilli(1900000000000),
			Seal: process.Seal{
				Digest:       strings.Repeat("a", 64),
				WorkspaceID:  "code",
				Root:         "/workspace/code",
				Cwd:          "/workspace/code/subdir",
				RootIdentity: root,
			},
		},
		Observation: process.Observation{
			Handle:             "retained-handle",
			Root:               process.RootExited,
			Waited:             true,
			ExitCode:           &code,
			GroupCleanup:       process.CleanupConfirmed,
			DescendantCleanup:  process.CleanupConfirmed,
			OutputDrained:      true,
			OutputLimitReached: true,
			CancelRequested:    true,
			TimedOut:           true,
			AuthorityLost:      true,
		}}
}

// Facts that do not allow the state keep the refusal the caller always had.
func TestObservedRefusesFactsThatContradictTheState(t *testing.T) {
	code := 0
	running := process.Observation{
		Root:              process.RootRunning,
		GroupCleanup:      process.CleanupPending,
		DescendantCleanup: process.CleanupPending,
	}
	waited := running
	waited.Waited = true
	ended := process.Observation{
		Supervisor:        process.SupervisorExited,
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		OutputDrained:     true,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupUnverified,
	}
	for name, out := range map[string]process.Reading{
		"waited while running":         {State: process.Running, Observation: waited},
		"terminal while running":       {State: process.Terminal, Observation: running},
		"running after the end":        {State: process.Running, Observation: ended},
		"terminal without the proof":   {State: process.Terminal, Observation: ended},
		"unknown over a contradiction": {State: process.Unknown, Observation: waited},
	} {
		result, err := observed(&out, nil)
		if f := commandfixture.FailureOf(t, err); result != nil || f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
			t.Error(name, result, f)
		}
	}
	if _, err := observed(&process.Reading{
		State:       process.Exited,
		Observation: ended,
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestObservedMapsAnEmptyReadAsUnknown(t *testing.T) {
	if _, err := observed(nil, nil); commandfixture.FailureOf(t, err).Code != "PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatal("empty read")
	}
	out, err := observed(&process.Reading{
		State: process.Running,
		Observation: process.Observation{
			Root:              process.RootRunning,
			GroupCleanup:      process.CleanupPending,
			DescendantCleanup: process.CleanupPending,
		},
	}, nil)
	if err != nil || out.Reading.State != process.Running {
		t.Fatal("read result lost")
	}
}

type observedFake struct {
	clientport.ObservationWorkspace
	original clientport.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original clientport.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe.Observe(process.Seal{
		WorkspaceID: "work",
		Root:        "/work",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}) {
		t.Fatal(got, err)
	}
}

// storedOutputDouble answers every chunk read with the same stored bytes.
type storedOutputDouble struct {
	commandfixture.Journal
	stored []byte
	loads  int
}

func (s *storedOutputDouble) PublishProcessTerminal(context.Context, process.Completion) (string, error) {
	return strings.Repeat("c", 64), nil
}

func (s *storedOutputDouble) LoadProcessOutput(context.Context, repoport.LoadProcessOutputParams) ([][]byte, error) {
	s.loads++
	return [][]byte{s.stored}, nil
}

// A released command is answered only with the published bytes: other stored
// bytes are an unknown outcome, and the store is not asked again.
func TestStoredReadRefusesAlteredJournalBytes(t *testing.T) {
	for name, tc := range map[string]struct {
		stored  string
		altered bool
	}{
		"published": {"out", false},
		"altered":   {"Out", true},
	} {
		h := newConnectorHarness(t)
		f := commandfixture.NewOwned(t, []byte("out"), nil, true)
		workspace := commandfixture.WorkspaceOf(f.Launch.Seal(), h.slot.Lease.(*commandfixture.Execution))
		journal := &storedOutputDouble{
			Journal: commandfixture.Journal{Reservation: f.R},
			stored:  []byte(tc.stored),
		}
		h.journal = journal
		p, err := h.run(t, "operation", false, f.S, workspace)
		if err != nil {
			t.Fatal(err)
		}
		<-p.CollectionDone()
		// The release of the output follows the publication on its own.
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
			released := false
			h.l.With(func(repoport.LedgerHeld[*commandcap.Attempt]) { released = p.Process().Released })
			if released {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(name, "output was not released")
			}
		}
		out, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{
			OperationID: "operation",
			Handle:      "owned-child",
		})
		if !tc.altered {
			if err != nil || string(out.Reading.Observation.Stdout) != "out" || journal.loads != 1 {
				t.Fatal(name, out, err, journal.loads)
			}
			continue
		}
		if failure := commandfixture.FailureOf(t, err); failure.Code != "PROCESS_OUTCOME_UNKNOWN" || !failure.Unknown || out != nil || journal.loads != 1 {
			t.Fatal(name, failure, out, journal.loads)
		}
	}
}

func TestStoredCommandsStayWithTheStartingClient(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		h := newConnectorHarness(t)
		result := storedResult()
		result.Scope.Host.Client = owner
		result.Scope.ConnectionID = result.Scope.Host.ConnectionID()
		h.slot.Served = result.Scope.Host
		h.slot.Served.Client = identity.ChatGPT
		if owner == identity.ChatGPT {
			h.slot.Served.Client = identity.ClaudeLocal
		}
		h.slot.Connection = h.slot.Served.ConnectionID()
		h.journal = &commandfixture.Stored{Result: &result}
		h.d.Observe = observeStub(func(process.Seal) (clientport.ObservationWorkspace, error) {
			t.Fatal("opened a foreign workspace")
			return nil, nil
		})
		for _, handle := range []string{result.Observation.Handle, "another"} {
			got, err := For(New(h.d), h.slot, nil).Read(t.Context(), ReadQuery{
				OperationID: result.Intent.OperationID,
				Handle:      handle,
			})
			if got != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
				t.Fatal(owner, got, err)
			}
		}
	}
}
