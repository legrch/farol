package delivery

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestUnknownAnswersItsPendingEdit(t *testing.T) {
	p := pending()
	out := p.Unknown()
	if out.Phase != "outcome_unknown" || out.Publication != "memory_only" || out.Failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" ||
		out.Settled() || !p.Answered("owner", second, out) {
		t.Fatal(out)
	}
}

func TestAnsweredTakesOnlyAnOutcomeOfThePendingEdit(t *testing.T) {
	p := pending()
	completed := func() *mutation.Outcome {
		before := p.BeforeSHA256
		return &mutation.Outcome{
			OperationID:        p.OperationID,
			WorkspaceID:        p.WorkspaceID,
			ComputerGeneration: p.ComputerGeneration,
			Phase:              "completed",
			Publication:        "durable",
			Receipt: &mutation.Receipt{
				Operation:    "edit",
				RelativePath: p.RelativePath,
				Bytes:        3,
				Replacements: 1,
				BeforeSHA256: &before,
				AfterSHA256:  strings.Repeat("b", 64),
			},
		}
	}
	if !p.Answered("owner", second, completed()) || p.Answered("owner", second, nil) || p.Answered("", second, completed()) {
		t.Fatal("the plain answers")
	}
	for name, change := range map[string]func(*mutation.Outcome){
		"operation":   func(o *mutation.Outcome) { o.OperationID = second },
		"workspace":   func(o *mutation.Outcome) { o.WorkspaceID = second },
		"generation":  func(o *mutation.Outcome) { o.ComputerGeneration++ },
		"publication": func(o *mutation.Outcome) { o.Publication = "unknown" },
		"phase":       func(o *mutation.Outcome) { o.Phase = "not_admitted" },
		"path":        func(o *mutation.Outcome) { o.Receipt.RelativePath = "b.txt" },
		"before":      func(o *mutation.Outcome) { *o.Receipt.BeforeSHA256 = strings.Repeat("c", 64) },
		"kind":        func(o *mutation.Outcome) { o.Receipt.Operation = "write" },
		"nothing":     func(o *mutation.Outcome) { o.Receipt.Replacements = 0 },
		"shape": func(o *mutation.Outcome) {
			o.Failure = &mutation.Failure{
				Code:   "WORKSPACE_EDIT_NO_MATCH",
				Source: "native-workspace",
			}
		},
	} {
		out := completed()
		change(out)
		if p.Answered("owner", second, out) {
			t.Error(name, "accepted")
		}
	}
}
