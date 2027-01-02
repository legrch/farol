package task

import (
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func executionEvent(n uint64) ExecutionEvent {
	return ExecutionEvent{
		RunID:           "run",
		DispatchID:      "dispatch",
		EventID:         strconv.FormatUint(n, 10),
		StreamID:        "selected-stream",
		Generation:      1,
		SourceSequence:  n,
		TimestampMillis: 100,
		Kind:            ToolStarted,
		Source:          RuntimeEvidence,
		Reference: Reference{
			ThreadID: "thread",
			TurnID:   "turn",
		},
		ItemID: "item",
	}
}
func TestBoundedEventTailDedupAndGap(t *testing.T) {
	var log EventLog
	for n := uint64(1); n <= 70; n++ {
		var err error
		log, err = log.Append(executionEvent(n), Codex)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !log.Valid("run", "dispatch", Codex, executionEvent(1).Reference) || len(log.Events) != 64 {
		t.Fatal("invalid bounded log")
	}
	if log.Events[0].Sequence != 7 {
		t.Fatal(log.Events[0])
	}
	duplicate := executionEvent(70)
	duplicate.SourceSequence = 71
	duplicate.TimestampMillis++
	again, err := log.Append(duplicate, Codex)
	if err != nil || again.LastSequence != 70 || again.LastSource != 71 || again.SourceGap {
		t.Fatal(again, err)
	}
	duplicate.ExitCode = 7
	if _, err := log.Append(duplicate, Codex); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
	conflict := executionEvent(70)
	conflict.ItemID = "different"
	if _, err := log.Append(conflict, Codex); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	replay := executionEvent(1)
	if _, err := log.Append(replay, Codex); !errors.Is(err, domain.ErrState) {
		t.Fatal("pruned replay appended", err)
	}
	gap := executionEvent(72)
	next, err := log.Append(gap, Codex)
	if err != nil || !next.SourceGap {
		t.Fatal(next, err)
	}
	generation := executionEvent(1)
	generation.Generation = 2
	next, err = next.Append(generation, Codex)
	if err != nil || !next.SourceGap || !next.Valid("run", "dispatch", Codex, generation.Reference) {
		t.Fatal(next, err)
	}
}
func TestEventFactsCannotUpgradeClaimsOrCrossRuns(t *testing.T) {
	for _, mutate := range []func(*ExecutionEvent){func(e *ExecutionEvent) { e.Source = ToolReceiptEvidence }, func(e *ExecutionEvent) { e.TimestampMillis = 0 }, func(e *ExecutionEvent) { e.Kind = "tests_passed" }, func(e *ExecutionEvent) { e.Reference.TurnID = "" }, func(e *ExecutionEvent) { e.CompletedSteps = 1 }, func(e *ExecutionEvent) { e.Sequence = 1 }} {
		e := executionEvent(1)
		mutate(&e)
		if _, err := (EventLog{}).Append(e, Codex); !errors.Is(err, domain.ErrInvalid) {
			t.Fatal(e, err)
		}
	}
	log, _ := (EventLog{}).Append(executionEvent(1), Codex)
	e := executionEvent(2)
	e.RunID = "other"
	if _, err := log.Append(e, Codex); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("cross-run append", err)
	}
}
