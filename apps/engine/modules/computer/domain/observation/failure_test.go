package observation_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/observation"
)

func TestFailureReportsItsCodeAndForbidsRetry(t *testing.T) {
	failure := &observation.Failure{Code: "WORKSPACE_IDENTITY_UNSUPPORTED"}
	if failure.Error() != "WORKSPACE_IDENTITY_UNSUPPORTED" || failure.Retry() != "never" {
		t.Fatalf("%q %q", failure.Error(), failure.Retry())
	}
}
