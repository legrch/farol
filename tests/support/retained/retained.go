// Package retained is what an earlier version left in a task's context and no
// program writes any more: the sessions of the phases nothing enters and the
// records of a summary request. The product reads them, so a test lays them
// here. A session is one the caller would have stored; a record is its stored
// bytes.
package retained

import (
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Begun is s with the compaction of request just opened.
func Begun(s session.Session, request session.Request) session.Session {
	s.Phase = session.Quiescing
	s.Operation = &session.Operation{Request: request, SourceEpoch: s.Epoch, SummaryDispatch: session.NotObserved}
	return s
}

// Offered is s with its stored checkpoint offered to the host.
func Offered(s session.Session) session.Session {
	s.Phase = session.HandoffOffered
	return s
}

// Confirmed is s with its checkpoint confirmed by the host as reference.
func Confirmed(s session.Session, reference string) session.Session {
	operation := *s.Operation
	operation.HostContextRef = &reference
	s.Phase, s.Operation = session.HostContextConfirmed, &operation
	return s
}

// Unknown is s stopped by code with the outcome of its compaction not known.
func Unknown(s session.Session, code string) session.Session {
	s.Phase, s.BlockedCode = session.OutcomeUnknown, &code
	return s
}

// Attempt is the record of how far a summary request came.
func Attempt(a session.Attempt) []byte {
	optional := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	return record("context_summary_attempt", "attempt", codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: a.OperationID},
		{Name: "binding", Value: a.Binding.Value()}, {Name: "source", Value: string(a.Source)},
		{Name: "sourceBoundary", Value: a.SourceBoundary}, {Name: "phase", Value: string(a.Phase)},
		{Name: "conversationUrl", Value: optional(a.ConversationURL)},
		{Name: "turnUserId", Value: optional(a.TurnUserID)},
		{Name: "turnAssistantId", Value: optional(a.TurnAssistantID)},
	})
}

// Original is the record of the history a summary was asked from.
func Original(o session.Original) []byte {
	return record("context_source", "source", codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: o.OperationID},
		{Name: "binding", Value: o.Binding.Value()}, {Name: "source", Value: string(o.Source)},
		{Name: "sourceBoundary", Value: o.SourceBoundary}, {Name: "variant", Value: string(o.Variant)},
		{Name: "history", Value: o.History},
	})
}

// Summary is the record of the content a summary gave.
func Summary(s session.Summary) []byte {
	return record("context_summary", "summary", codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: s.OperationID},
		{Name: "binding", Value: s.Binding.Value()}, {Name: "providerOperationId", Value: s.ProviderOperationID},
		{Name: "sourceCursor", Value: s.SourceCursor}, {Name: "content", Value: s.Content.Value()},
	})
}

func record(kind, name string, value codec.Object) []byte {
	return append(session.Encode(codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "kind", Value: kind}, {Name: name, Value: value},
	}), '\n')
}

// Write lays a record at its path in a context store, as private as the store
// keeps its own.
func Write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
