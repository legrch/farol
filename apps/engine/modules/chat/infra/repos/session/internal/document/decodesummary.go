package document

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	summaryKind     = "context_summary"
	SummaryCode     = "CONTEXT_SUMMARY"
	summaryMismatch = Code("CONTEXT_SUMMARY_BINDING_MISMATCH")
)

// readSummary reads everything but the content, which the caller validates
// against its budget.
func readSummary(value any) (session.Summary, any, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "providerOperationId", "sourceCursor", "content")
	if !ok || f["schemaVersion"] != 1.0 {
		return session.Summary{}, nil, false
	}
	var s session.Summary
	var valid [4]bool
	s.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	s.Binding, valid[1] = session.ReadBinding(f["binding"])
	s.ProviderOperationID, valid[2] = session.Text(f["providerOperationId"], identityLimit)
	s.SourceCursor, valid[3] = session.Text(f["sourceCursor"], cursorLimit)
	return s, f["content"], valid == [4]bool{true, true, true, true}
}

func DecodeSummary(value any, binding session.Binding, maximumContent int) (session.Summary, error) {
	f, ok := wrapped(value, summaryKind, "summary")
	var s session.Summary
	var content any
	if ok {
		s, content, ok = readSummary(f["summary"])
	}
	if !ok {
		return session.Summary{}, fault(value, SummaryCode)
	}
	if s.Binding != binding {
		return session.Summary{}, summaryMismatch
	}
	valid, err := session.ValidateContent(content, maximumContent)
	if err != nil {
		return session.Summary{}, err
	}
	s.Content = valid
	return s, nil
}
