package process

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// A Start that failed after it was entered leaves a finished record whose
// collector has not settled it yet. A read in that window reaches the engine
// and is refused; after the collector records its uncertainty the same read
// is unknown.
func TestReadBeforeAndAfterCollectorSettlesAFailedStart(t *testing.T) {
	// suspected defect D1: refused before settlement, unknown after; not fixed (R8)
	h := newConnectorHarness(t)
	p := staged{Owner: h.slot, Origin: connectorScopeDouble(), Service: h.owned.s,
		Workspace: workspaceFixture(h.owned.launch.seal, h.owned.lease.execution), CollectionDone: make(chan struct{})}.Attempt()
	h.l.records["operation"] = &recordDouble{attempt: p, pending: true}
	// The engine's Dispatch is entered and its reservation ACK is lost.
	h.owned.r.err = errors.New("lost reservation ACK")
	_, started := h.owned.s.Dispatch(context.Background())
	if f := failureOf(t, started); f.Code != "PROCESS_RESERVATION_UNKNOWN" || !f.Unknown || h.owned.r.calls != 1 {
		t.Fatal("start did not end uncertain", f)
	}
	// Finish the record as Start does: the mapped failure, never settled.
	h.l.With(func(held repo.LedgerHeld[*Attempt]) {
		held.Finish("operation", ledger.Outcome{Failure: processdomain.Refused(started), Settled: false})
	})
	if r := h.l.records["operation"]; r.pending || r.settled || failureOf(t, r.failure).Code != "PROCESS_RESERVATION_UNKNOWN" {
		t.Fatal("record was not finished with the uncertain start", r)
	}
	query := ReadQuery{OperationID: "operation", Handle: "owned-child"}
	_, err := For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := failureOf(t, err); f.Code != "PROCESS_HANDLE_MISMATCH" || f.Unknown {
		t.Fatal("read before settlement changed", f)
	}
	h.l.With(func(repo.LedgerHeld[*Attempt]) { editAttempt(p, func(f *staged) { f.CollectionErr = uncertain() }) })
	_, err = For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := failureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("read after settlement changed", f)
	}
}

func TestReadRefusesBeforeReachingTheEngine(t *testing.T) {
	for name, tc := range map[string]struct {
		stage   func(h *connectorHarness)
		code    string
		unknown bool
	}{
		"other-kind": {func(h *connectorHarness) { h.stage("operation", nil, true) }, "PROCESS_HANDLE_MISMATCH", false},
		"pending": {func(h *connectorHarness) {
			h.stage("operation", staged{}.Attempt(), false)
			h.l.records["operation"].pending = true
		}, "PROCESS_OUTCOME_UNKNOWN", true},
		"no-engine": {func(h *connectorHarness) {
			h.stage("operation", staged{CollectionDone: make(chan struct{})}.Attempt(), true)
		}, "PROCESS_UNAVAILABLE", false},
		"cancel-lost": {func(h *connectorHarness) { h.stage("operation", staged{CancelUnknown: true}.Attempt(), true) }, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		h := newConnectorHarness(t)
		tc.stage(h)
		_, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation", Handle: "h"})
		if f := failureOf(t, err); f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
	}
	h := newConnectorHarness(t)
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "bad id"}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("invalid operation read")
	}
	h.slot.admitFn = func() error { return errors.New("withdrawn") }
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation"}); err == nil || err.Error() != "withdrawn" {
		t.Fatal("admission error was not kept", err)
	}
}

func TestARestedRecordIsReadFromTheJournal(t *testing.T) {
	h := newConnectorHarness(t)
	stored := &storedDouble{}
	h.d.Journal = stored
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.l.records["operation"] = &recordDouble{settled: true, rested: true}
	c := New(h.d)
	_, err := For(c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation", Handle: "h"})
	if f := failureOf(t, err); f.Code != "PROCESS_RESULT_UNAVAILABLE" || len(stored.loads) != 1 {
		t.Fatal("the journal was not asked", f, stored.loads)
	}
	// A read that held the original while its record left memory stays good;
	// another owner in its place does not.
	read := &guard{c: c, operation: "operation", original: staged{}.Attempt()}
	current := func() (err error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { _, err = read.current(held) })
		return err
	}
	if err := current(); err != nil {
		t.Fatal("resting broke a read", err)
	}
	h.stage("operation", staged{}.Attempt(), true)
	if f := failureOf(t, current()); f.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("another owner passed", f)
	}
}

func TestColdReadClassifiesTheStoredResult(t *testing.T) {
	h := newConnectorHarness(t)
	lease, err := For(h.c, h.slot, nil).lease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	query := ReadQuery{OperationID: "operation", Handle: "h"}
	if _, err := h.c.cold(context.Background(), lease, query); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cold read without an observer")
	}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("replaced") }
	stored := &storedDouble{}
	h.d.Journal = stored
	if _, err := New(h.d).cold(context.Background(), lease, query); failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("absent stored result")
	}
	stored.err = errors.New("disk")
	if f := failureOf(t, func() error { _, err := New(h.d).cold(context.Background(), lease, query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("unreadable stored result")
	}
	if len(stored.loads) != 2 || stored.loads[0] != (mutation.Identity{Scope: mutation.ScopeConnector, OperationID: "operation", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal("stored lookup crossed its identity", stored.loads)
	}
	// Any original owner beats cold disk bytes.
	h.stage("operation", staged{}.Attempt(), true)
	if f := failureOf(t, func() error { _, err := New(h.d).cold(context.Background(), lease, query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(stored.loads) != 2 {
		t.Fatal("cold read passed a retained owner")
	}
}

func TestColdLegacyResultIsPrivateToChatGPT(t *testing.T) {
	h := newConnectorHarness(t)
	result := storedResult()
	h.d.Journal = &storedDouble{result: &result}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) {
		t.Fatal("opened a foreign workspace")
		return nil, nil
	}
	h.slot.connection = "other"
	_, err := For(New(h.d), h.slot, nil).Read(t.Context(), ReadQuery{OperationID: result.Intent.OperationID, Handle: result.Observation.Handle})
	if failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal(err)
	}
}

// storedResult is one completed command of the original connector.
func storedResult() processdomain.Completion {
	binding := authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7}, ParticipantID: "participant", TurnID: "turn"}
	root := authority.RootIdentity{Device: "1", Inode: "2"}
	code := 4
	return processdomain.Completion{Scope: connectorScopeDouble(),
		Intent: processdomain.Intent{OperationID: "original-operation", Binding: binding, Deadline: time.UnixMilli(1900000000000), Seal: processdomain.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "code", Root: "/workspace/code", Cwd: "/workspace/code/subdir", RootIdentity: root}},
		Observation: processdomain.Observation{Handle: "retained-handle", Root: processdomain.RootExited, Waited: true, ExitCode: &code, GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupConfirmed, OutputDrained: true,
			OutputLimitReached: true, CancelRequested: true, TimedOut: true, AuthorityLost: true}}
}

// Facts that do not allow the state keep the refusal the caller always had.
func TestObservedRefusesFactsThatContradictTheState(t *testing.T) {
	code := 0
	running := processdomain.Observation{Root: processdomain.RootRunning, GroupCleanup: processdomain.CleanupPending, DescendantCleanup: processdomain.CleanupPending}
	waited := running
	waited.Waited = true
	ended := processdomain.Observation{Supervisor: processdomain.SupervisorExited, Root: processdomain.RootExited, Waited: true, ExitCode: &code, OutputDrained: true,
		GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupUnverified}
	for name, out := range map[string]processdomain.Reading{
		"waited while running":         {State: processdomain.Running, Observation: waited},
		"terminal while running":       {State: processdomain.Terminal, Observation: running},
		"running after the end":        {State: processdomain.Running, Observation: ended},
		"terminal without the proof":   {State: processdomain.Terminal, Observation: ended},
		"unknown over a contradiction": {State: processdomain.Unknown, Observation: waited},
	} {
		result, err := observed(&out, nil)
		if f := failureOf(t, err); result != nil || f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
			t.Error(name, result, f)
		}
	}
	if _, err := observed(&processdomain.Reading{State: processdomain.Exited, Observation: ended}, nil); err != nil {
		t.Fatal(err)
	}
}
