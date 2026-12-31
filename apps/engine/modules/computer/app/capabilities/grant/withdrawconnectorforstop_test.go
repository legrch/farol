package grant

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestWithdrawConnectorForStopIsTheStoresOneCall(t *testing.T) {
	cause := errors.New("stop refused")
	s := publishedStore()
	s.stopErr = cause
	if err := over(t, s).WithdrawConnectorForStop(context.Background(), "parent", "main"); err != cause || !slices.Equal(s.calls, []string{"stop parent main"}) {
		t.Fatal(err, s.calls)
	}
	var none *Capability
	requireUnavailable(t, "no owner", none.WithdrawConnectorForStop(context.Background(), "parent", "main"))
}
