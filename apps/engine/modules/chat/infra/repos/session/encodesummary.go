package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	summaryKind     = "context_summary"
	summaryCode     = "CONTEXT_SUMMARY"
	summaryMismatch = Code("CONTEXT_SUMMARY_BINDING_MISMATCH")
)

type Summary = session.Summary

func summaryValue(s Summary) codec.Object {
	return codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: s.OperationID},
		{Name: "binding", Value: s.Binding.Value()}, {Name: "providerOperationId", Value: s.ProviderOperationID},
		{Name: "sourceCursor", Value: s.SourceCursor}, {Name: "content", Value: s.Content.Value()},
	}
}

// readSummary reads everything but the content, which the caller validates
// against its budget.
func readSummary(value any) (Summary, any, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "providerOperationId", "sourceCursor", "content")
	if !ok || f["schemaVersion"] != 1.0 {
		return Summary{}, nil, false
	}
	var s Summary
	var valid [4]bool
	s.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	s.Binding, valid[1] = session.ReadBinding(f["binding"])
	s.ProviderOperationID, valid[2] = session.Text(f["providerOperationId"], identityLimit)
	s.SourceCursor, valid[3] = session.Text(f["sourceCursor"], cursorLimit)
	return s, f["content"], valid == [4]bool{true, true, true, true}
}

func EncodeSummary(summary Summary, maximumContent int) ([]byte, error) {
	read, content, ok := readSummary(summaryValue(summary))
	if !ok {
		return nil, Code(summaryCode + "_INVALID")
	}
	valid, err := session.ValidateContent(content, maximumContent)
	if err != nil {
		return nil, err
	}
	read.Content = valid
	return body(summaryCode, summaryKind, "summary", summaryValue(read))
}

func DecodeSummary(value any, binding session.Binding, maximumContent int) (Summary, error) {
	f, ok := wrapped(value, summaryKind, "summary")
	var s Summary
	var content any
	if ok {
		s, content, ok = readSummary(f["summary"])
	}
	if !ok {
		return Summary{}, fault(value, summaryCode)
	}
	if s.Binding != binding {
		return Summary{}, summaryMismatch
	}
	valid, err := session.ValidateContent(content, maximumContent)
	if err != nil {
		return Summary{}, err
	}
	s.Content = valid
	return s, nil
}
