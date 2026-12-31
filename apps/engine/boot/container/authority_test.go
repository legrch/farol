package container

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestAdmissionsReadCurrentFactsBeforeTheSlot(t *testing.T) {
	seen := false
	ask := admissions(func() host.Facts { seen = true; return host.Facts{Closed: true} }, func() bool { return seen })
	if seen || ask() != (rules.Facts{Closed: true, Connecting: true}) {
		t.Fatal("stale admissions")
	}
}
