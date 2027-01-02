package mutation

import (
	"reflect"
	"strings"
	"testing"
)

const (
	askedOperation = "00000000-0000-4000-8000-000000000003"
	unknownCode    = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
)

func askedOutcome() *Outcome {
	before := strings.Repeat("a", 64)
	return &Outcome{
		OperationID:        askedOperation,
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "completed",
		Publication:        "durable",
		Receipt: &Receipt{
			Operation:    "edit",
			RelativePath: "note.md",
			Bytes:        7,
			Replacements: 1,
			BeforeSHA256: &before,
			AfterSHA256:  before,
		},
	}
}

func TestOutcomeRefusesACrossedAnswer(t *testing.T) {
	asked := Asked{
		OperationID:        askedOperation,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		ComputerGeneration: 3,
	}
	ended := func(phase, code, source string) func(*Outcome) {
		return func(v *Outcome) {
			v.Phase, v.Receipt, v.Failure = phase, nil, &Failure{
				Code:   code,
				Source: source,
			}
		}
	}
	for name, change := range map[string]func(*Outcome){
		"exact":       func(*Outcome) {},
		"memory only": func(v *Outcome) { v.Publication = "memory_only" },
		"most bytes":  func(v *Outcome) { v.Receipt.Bytes = 8 * 1024 * 1024 },
		"most edits":  func(v *Outcome) { v.Receipt.Replacements = 256 },
		"failed":      ended("failed", "AUTHORITY_PATH_DENIED", "task-grant"),
		"unknown":     ended("outcome_unknown", unknownCode, "operation-store"),
	} {
		out := askedOutcome()
		change(out)
		if !out.Answers(asked) {
			t.Error(name, "is refused")
		}
	}
	for name, change := range map[string]func(*Outcome){
		"operation":         func(v *Outcome) { v.OperationID = "other" },
		"workspace":         func(v *Outcome) { v.WorkspaceID = "other" },
		"generation":        func(v *Outcome) { v.ComputerGeneration = 4 },
		"path":              func(v *Outcome) { v.Receipt.RelativePath = "other.md" },
		"kind":              func(v *Outcome) { v.Receipt.Operation = "write" },
		"bytes":             func(v *Outcome) { v.Receipt.Bytes = 8*1024*1024 + 1 },
		"none":              func(v *Outcome) { v.Receipt.Replacements = 0 },
		"replacements":      func(v *Outcome) { v.Receipt.Replacements = 257 },
		"before":            func(v *Outcome) { v.Receipt.BeforeSHA256 = nil },
		"before shape":      func(v *Outcome) { *v.Receipt.BeforeSHA256 = "a" },
		"after shape":       func(v *Outcome) { v.Receipt.AfterSHA256 = strings.Repeat("A", 64) },
		"no receipt":        func(v *Outcome) { v.Receipt = nil },
		"phase":             func(v *Outcome) { v.Phase = "prepared" },
		"no phase":          func(v *Outcome) { v.Phase = "" },
		"both":              func(v *Outcome) { v.Failure = &Failure{} },
		"publication":       func(v *Outcome) { v.Publication = "elsewhere" },
		"unknown as failed": ended("failed", unknownCode, "operation-store"),
		"failed as unknown": ended("outcome_unknown", "AUTHORITY_PATH_DENIED", "task-grant"),
		"no failure":        func(v *Outcome) { v.Phase, v.Receipt = "failed", nil },
		"no code":           ended("failed", "", "task-grant"),
		"no source":         ended("failed", "AUTHORITY_PATH_DENIED", ""),
		"long code":         ended("failed", strings.Repeat("A", 257), "task-grant"),
		"lines":             ended("failed", "AUTHORITY_PATH_DENIED", "task\ngrant"),
		"failure and receipt": func(v *Outcome) {
			v.Phase, v.Failure = "failed", &Failure{
				Code:   "AUTHORITY_PATH_DENIED",
				Source: "task-grant",
			}
		},
	} {
		out := askedOutcome()
		change(out)
		if out.Answers(asked) {
			t.Error(name, "is accepted")
		}
	}
	if (*Outcome)(nil).Answers(asked) {
		t.Fatal("absent answer accepted")
	}
}

func TestOnlyADurableTerminalSettles(t *testing.T) {
	for _, test := range []struct {
		phase       string
		publication string
		settled     bool
	}{
		{"completed", "durable", true},
		{"failed", "durable", true},
		{"outcome_unknown", "durable", false},
		{"prepared", "durable", false},
		{"completed", "memory_only", false},
		{"failed", "memory_only", false},
	} {
		if out := (&Outcome{
			Phase:       test.phase,
			Publication: test.publication,
		}); out.Settled() != test.settled {
			t.Error(test.phase, test.publication)
		}
	}
	if (*Outcome)(nil).Settled() {
		t.Error("no outcome settles")
	}
}

func TestOutcomeOfTellsWhatTheRecordHolds(t *testing.T) {
	binding := Binding{
		Identity: Identity{
			Scope:       ScopeOwnerSettings,
			OperationID: askedOperation,
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		ComputerGeneration: 3,
		RequestDigest:      strings.Repeat("a", 64),
	}
	prepared, err := NewPrepared(binding)
	if err != nil {
		t.Fatal(err)
	}
	before := strings.Repeat("b", 64)
	completed, err := prepared.Complete(Receipt{
		Operation:    EditKind,
		RelativePath: "note.md",
		Bytes:        7,
		Replacements: 1,
		BeforeSHA256: &before,
		AfterSHA256:  strings.Repeat("c", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := prepared.Refuse(Failure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
	})
	if err != nil {
		t.Fatal(err)
	}
	told := func(phase, publication string, receipt *Receipt, failure *Failure) Outcome {
		return Outcome{
			OperationID:        askedOperation,
			WorkspaceID:        "work",
			ComputerGeneration: 3,
			Phase:              phase,
			Publication:        publication,
			Receipt:            receipt,
			Failure:            failure,
		}
	}
	for name, tc := range map[string]struct {
		record      *State
		publication string
		want        Outcome
	}{
		"completed": {completed, "durable", told("completed", "durable", &Receipt{
			Operation:    "edit",
			RelativePath: "note.md",
			Bytes:        7,
			Replacements: 1,
			BeforeSHA256: &before,
			AfterSHA256:  strings.Repeat("c", 64),
		}, nil)},
		"failed": {failed, "memory_only", told("failed", "memory_only", nil, &Failure{
			Code:   "AUTHORITY_PATH_DENIED",
			Source: "task-grant",
		})},
		"prepared": {prepared, "durable", told("outcome_unknown", "durable", nil, &Failure{
			Code:   unknownCode,
			Source: "operation-store",
		})},
	} {
		got := OutcomeOf(tc.record, tc.publication)
		if !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
		if got.Receipt != nil {
			*got.Receipt.BeforeSHA256 = "caller"
			if *tc.record.Receipt().BeforeSHA256 != strings.Repeat("b", 64) {
				t.Error(name, "the outcome shares the record's hash")
			}
		}
	}
}

func TestACloneOfAnOutcomeSharesNothing(t *testing.T) {
	var none *Outcome
	hash := "before"
	o := &Outcome{
		OperationID: "op",
		Receipt: &Receipt{
			RelativePath: "a",
			BeforeSHA256: &hash,
		},
		Failure: &Failure{Code: "code"},
	}
	c := o.Clone()
	c.Receipt.RelativePath, *c.Receipt.BeforeSHA256, c.Failure.Code = "b", "other", "else"
	if none.Clone() != nil || o.Receipt.RelativePath != "a" || hash != "before" || o.Failure.Code != "code" || c.OperationID != "op" {
		t.Fatal(o.Receipt, o.Failure)
	}
}
