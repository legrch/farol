package grant

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestWithdrawConnectorForStopIsTheStoresOneCall(t *testing.T) {
	cause := errors.New("stop refused")
	s := publishedStore()
	s.stopErr = cause
	if err := over(t, s).WithdrawConnectorForStop(context.Background(), capabilityport.WithdrawConnectorForStopParams{
		ParentID:      "parent",
		ParticipantID: "main",
	}); err != cause || !slices.Equal(s.calls, []string{"stop parent main"}) {
		t.Fatal(err, s.calls)
	}
	var none *Capability
	requireUnavailable(t, "no owner", none.WithdrawConnectorForStop(context.Background(), capabilityport.WithdrawConnectorForStopParams{
		ParentID:      "parent",
		ParticipantID: "main",
	}))
}
