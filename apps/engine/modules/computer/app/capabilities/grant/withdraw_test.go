package grant

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestWithdrawConnectorRevokesInOneStoreCall(t *testing.T) {
	s := publishedStore()
	if err := over(t, s).WithdrawConnector(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.calls, []string{"revoke"}) {
		t.Fatal(s.calls)
	}
}

func TestWithdrawConnectorKeepsTheStoreClassification(t *testing.T) {
	for _, cause := range []error{
		authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "participant"),
		unavailable(),
		committedUnknown(authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")),
	} {
		s := publishedStore()
		s.revokeErr = cause
		if err := over(t, s).WithdrawConnector(t.Context(), "main"); err != cause || !slices.Equal(s.calls, []string{"revoke"}) {
			t.Fatal(err, s.calls)
		}
	}
}
