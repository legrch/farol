package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func roundTripSummary(v any, b session.Binding) ([]byte, error) {
	s, err := DecodeSummary(v, b, contentBudget)
	if err != nil {
		return nil, err
	}
	return retained.Summary(s), nil
}

func looseSummary(t *testing.T, value any) Summary {
	t.Helper()
	f := members(value)
	return Summary{
		OperationID: str(f["operationId"]), Binding: looseBinding(f["binding"]),
		ProviderOperationID: str(f["providerOperationId"]), SourceCursor: str(f["sourceCursor"]),
		Content: looseContent(t, f["content"]),
	}
}
