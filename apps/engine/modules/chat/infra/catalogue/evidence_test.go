package catalogue_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/catalogue"
)

func TestEvidenceIsDetachedAndAccountEpochBound(t *testing.T) {
	s := read(t, selection.PlanInference, planJSON)
	evidence := catalogue.Evidence{Scope: s.Scope, Epoch: s.Epoch, Models: map[string]selection.Capabilities{"fixture-model": caps()}}
	out, err := catalogue.WithEvidence(s, evidence)
	if err != nil {
		t.Fatal(err)
	}
	out.Entries[0].Efforts[0] = "changed"
	evidence.Models["fixture-model"] = selection.Capabilities{}
	if s.Entries[0].Efforts[0] != "deliberate" || s.Entries[0].Capabilities.Text != selection.Unknown {
		t.Fatal("source evidence mutated")
	}
	evidence.Epoch++
	if _, err := catalogue.WithEvidence(s, evidence); err == nil {
		t.Fatal("stale evidence applied")
	}
}
