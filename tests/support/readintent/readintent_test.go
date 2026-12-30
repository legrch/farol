package readintent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// Replays and crossed requests edit their own copy of the input.
func TestModelInputsAreIndependent(t *testing.T) {
	first := Model(intent.Receipt{})
	*first.Requested.Effort = "high"
	first.Profiles[0].Efforts[0].Resolved = "high"
	next := Model(intent.Receipt{})
	if *next.Requested.Effort != "low" || next.Profiles[0].Efforts[0].Resolved != "low" {
		t.Fatal("a prior selection changed the next request")
	}
}
