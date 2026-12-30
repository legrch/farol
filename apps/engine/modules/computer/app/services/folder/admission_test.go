package folder

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestAdmissionsReadCurrentFactsBeforeTheSlot(t *testing.T) {
	seen := false
	ask := Admissions(func() capability.ResumeFacts { seen = true; return capability.ResumeFacts{Closed: true} }, func() bool { return seen })
	if seen || ask() != (Facts{Closed: true, Connecting: true}) {
		t.Fatal("stale admissions")
	}
}
