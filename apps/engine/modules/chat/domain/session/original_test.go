package session

import "testing"

// The variants are written into the original's record.
func TestOriginalVariantNames(t *testing.T) {
	if ReplacementHistory != "unary_replacement_history" || CompactionItem != "streamed_compaction_item" {
		t.Error(ReplacementHistory, CompactionItem)
	}
}

func TestAnOriginalAnswersItsOwnAskAlone(t *testing.T) {
	original := Original{
		OperationID:    "operation",
		Binding:        Binding{TaskID: "task"},
		Source:         RetainedAgent,
		SourceBoundary: "message",
	}
	ask := SummaryAsk{
		Binding: original.Binding,
		Request: Request{
			OperationID:    "operation",
			Source:         RetainedAgent,
			SourceBoundary: "message",
		},
	}
	if !original.Answers(ask) {
		t.Fatal("its own")
	}
	for name, change := range map[string]func(*SummaryAsk){
		"binding":   func(a *SummaryAsk) { a.Binding.TaskID = "other" },
		"operation": func(a *SummaryAsk) { a.Request.OperationID = "other" },
		"source":    func(a *SummaryAsk) { a.Request.Source = CanonicalHistory },
		"boundary":  func(a *SummaryAsk) { a.Request.SourceBoundary = "other" },
	} {
		other := ask
		change(&other)
		if original.Answers(other) {
			t.Error(name)
		}
	}
}
