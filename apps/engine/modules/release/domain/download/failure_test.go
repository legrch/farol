package download

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestFailureTellsKnownFromUnknown(t *testing.T) {
	known := Refuse(selection.DiskFull, ReasonDisk)
	if known.Unknown || known.Error() != "disk_full: disk_full" {
		t.Fatalf("known = %+v", known)
	}
	if unknown := Uncertain(ReasonCleanup); !unknown.Unknown || unknown.Refusal != selection.Interrupted {
		t.Fatalf("unknown = %+v", unknown)
	}
}
