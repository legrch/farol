package session

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

func TestAKeptSummaryIsAReceipt(t *testing.T) {
	content := Content{
		Goal:         "goal",
		NextSafeStep: "continue",
	}
	kept := Summary{
		OperationID:         "operation",
		ProviderOperationID: "provider",
		SourceCursor:        "cursor",
		Content:             content,
	}
	want := SummaryReceipt{
		Outcome:             ReceiptCompleted,
		ProviderOperationID: "provider",
		SourceCursor:        "cursor",
		Content:             content.Value(),
		Summarizer: codec.Object{
			{
				Name:  "engine",
				Value: "current_chatgpt",
			}, {
				Name:  "provider",
				Value: "chatgpt-web",
			},
			{
				Name:  "observedModel",
				Value: nil,
			}, {
				Name:  "observedEffort",
				Value: nil,
			},
			{
				Name:  "providerOperationId",
				Value: "provider",
			},
			{
				Name:  "sourceBoundary",
				Value: "boundary",
			}, {
				Name:  "sourceCursor",
				Value: "cursor",
			},
		},
	}
	if got := kept.Receipt("boundary"); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}
