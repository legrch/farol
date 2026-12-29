package mutation_test

import (
	"errors"
	"fmt"
	"testing"

	peer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
)

func TestConsumerFindsTheAttemptBeforeItsRefusal(t *testing.T) {
	cause := &peer.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: "never"}
	attempt := &peer.UnsettledError{Cause: cause}
	wrapped := fmt.Errorf("call: %w", peer.ConnectorFailure(attempt))
	var marker *peer.UnsettledError
	var refusal *peer.Failure
	if !peer.Unsettled(wrapped) || !errors.As(wrapped, &marker) || !errors.Is(wrapped, attempt) ||
		!errors.As(wrapped, &refusal) || !errors.Is(wrapped, cause) || refusal != cause {
		t.Fatal(wrapped)
	}
}
