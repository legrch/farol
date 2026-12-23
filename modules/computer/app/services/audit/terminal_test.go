package audit

import (
	"testing"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

var process = audit.Reference{Owner: "computer.process", OperationID: "op", BuildID: "build", RuntimeID: "runtime", Binding: "requested"}

func ended() audit.Fact {
	code := uint32(3)
	return audit.Fact{OperationID: "op", BuildID: "build", RuntimeID: "runtime", ExitCode: &code,
		Facts: audit.Facts{RootWaited: true, OutputDrained: true, GroupCleanup: "confirmed", DescendantCleanup: "confirmed"}}
}

func startedEntry(t *testing.T, id int) []byte {
	t.Helper()
	ref := process
	generation := "generation"
	ref.BackendGeneration = &generation
	return entry(t, id, map[string]any{"kind": "computer_shell_start", "outcome": "unknown", "code": "PROCESS_OUTCOME_UNKNOWN",
		"schema": "farol.operation/2", "operationRef": ref, "subjectRef": nil, "timing": nil, "exit": nil, "executionFacts": nil})
}

func TestAnEndIsRecordedOnceForAStartTheLogHolds(t *testing.T) {
	s, store, _ := composed(t)
	if got := s.record(process, ended()); got != Unavailable {
		t.Fatal("without a start", got)
	}
	appended(t, s, startedEntry(t, 1))
	for _, damage := range []func(){func() { store.corrupt = 1 }, func() { store.corrupt, store.incomplete = 0, true }} {
		damage()
		if got := s.record(process, ended()); got != Unavailable {
			t.Fatal("over a damaged view", got)
		}
	}
	store.incomplete = false
	if got := s.record(process, ended()); got != "recorded" {
		t.Fatal(got)
	}
	if got := s.record(process, ended()); got != "duplicate" {
		t.Fatal(got)
	}
	other := ended()
	other.Facts.TimedOut = true
	if got := s.record(process, other); got != "conflict" {
		t.Fatal(got)
	}
	bad := ended()
	bad.Facts.OutputDrained = false
	if got := s.record(process, bad); got != Unavailable || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
}

func TestAnUncertainObservationIsNeverWrittenAgain(t *testing.T) {
	for name, damage := range map[string]func(*memory){
		"failed write": func(m *memory) { m.fail = true },
		"lost answer":  func(m *memory) { m.lose = true },
		"not retained": func(m *memory) { m.hide = true },
	} {
		s, store, _ := composed(t)
		appended(t, s, startedEntry(t, 1))
		damage(store)
		if got := s.record(process, ended()); got != Unknown {
			t.Fatal(name, got)
		}
		store.fail, store.lose, store.hide = false, false, false
		writes := store.appends
		if got := s.record(process, ended()); got != Unknown || store.appends != writes {
			t.Fatal(name, "written again", got)
		}
	}
}

func TestPastTheUncertainBoundNothingMoreIsRecorded(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, startedEntry(t, 1))
	for n := range unknownLimit {
		s.unknown[audit.Process{OperationID: string(rune(n + 1000))}] = true
	}
	writes := store.appends
	if got := s.record(process, ended()); got != Unavailable || store.appends != writes {
		t.Fatal(got)
	}
}
