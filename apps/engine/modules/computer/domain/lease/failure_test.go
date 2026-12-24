package lease_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/lease"
)

func TestFailureReportsItsCodeAndForbidsRetry(t *testing.T) {
	failure := &lease.Failure{Code: "WORKSPACE_ANCHOR_UNAVAILABLE"}
	if failure.Error() != "WORKSPACE_ANCHOR_UNAVAILABLE" || failure.Retry() != "never" {
		t.Fatalf("%q %q", failure.Error(), failure.Retry())
	}
}
