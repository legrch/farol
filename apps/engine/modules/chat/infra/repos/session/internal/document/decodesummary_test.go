//go:build darwin || linux

package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestDecodeSummaryChecksTheBindingBeforeTheContentBudget(t *testing.T) {
	s := session.Summary{
		OperationID:         "op",
		Binding:             binding,
		ProviderOperationID: "provider",
		SourceCursor:        "next",
		Content:             content("  next goal  "),
	}
	value := retained.Parsed(t, string(retained.Summary(s)))
	if got, err := DecodeSummary(value, binding, contentBudget); err != nil || got.Content.Goal != "next goal" {
		t.Fatal(got, err)
	}
	if _, err := DecodeSummary(value, otherBinding("other"), 1); err != summaryMismatch {
		t.Fatal(err)
	}
	if _, err := DecodeSummary(value, binding, 1); err != domain.ErrCheckpointContentOversized {
		t.Fatal(err)
	}
}
