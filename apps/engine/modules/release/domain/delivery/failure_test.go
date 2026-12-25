package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestARefusalIsTheCodeTheWindowKnows(t *testing.T) {
	for refusal, want := range map[selection.Refusal]Code{
		selection.PackageMismatch: PackageRefused, selection.DiskFull: NoRoom, selection.NetworkFailure: "UPDATE_NETWORK_FAILURE",
	} {
		if got := CodeOf(refusal); got != want {
			t.Errorf("%s = %s", refusal, got)
		}
	}
}

func TestOnlyAnUncertainFailureLeavesTheDiskUnknown(t *testing.T) {
	if known := Refuse(NoRoom); known.Unknown || known.Error() != "UPDATE_DISK_FULL" {
		t.Error(known)
	}
	if !Uncertain(StagingUnknown).Unknown {
		t.Error("an uncertain failure is known")
	}
}
