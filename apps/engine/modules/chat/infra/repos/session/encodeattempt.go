package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	attemptKind     = "context_summary_attempt"
	attemptCode     = "CONTEXT_SUMMARY_ATTEMPT"
	attemptMismatch = Code("CONTEXT_SUMMARY_ATTEMPT_BINDING_MISMATCH")
)

const (
	urlLimit  = 2048
	turnLimit = 256
)

type (
	Progress = session.Progress
	Attempt  = session.Attempt
)

const (
	Prepared     = session.Prepared
	PossibleSend = session.PossibleSend
	Unresolved   = session.SentUnknown
)

func nullable(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func attemptValue(a Attempt) codec.Object {
	return codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: a.OperationID},
		{Name: "binding", Value: a.Binding.Value()}, {Name: "source", Value: string(a.Source)},
		{Name: "sourceBoundary", Value: a.SourceBoundary}, {Name: "phase", Value: string(a.Phase)},
		{Name: "conversationUrl", Value: nullable(a.ConversationURL)},
		{Name: "turnUserId", Value: nullable(a.TurnUserID)},
		{Name: "turnAssistantId", Value: nullable(a.TurnAssistantID)},
	}
}

func readAttempt(value any) (Attempt, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "source", "sourceBoundary", "phase", "conversationUrl", "turnUserId", "turnAssistantId")
	if !ok || f["schemaVersion"] != 1.0 {
		return Attempt{}, false
	}
	var a Attempt
	var valid [8]bool
	a.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	a.Binding, valid[1] = session.ReadBinding(f["binding"])
	source, _ := f["source"].(string)
	a.Source = session.Source(source)
	valid[2] = a.Source.Valid()
	a.SourceBoundary, valid[3] = session.Text(f["sourceBoundary"], identityLimit)
	phase, _ := f["phase"].(string)
	a.Phase = Progress(phase)
	valid[4] = a.Phase == Prepared || a.Phase == PossibleSend || a.Phase == Unresolved
	a.ConversationURL, valid[5] = session.Nullable(f["conversationUrl"], urlLimit)
	a.TurnUserID, valid[6] = session.Nullable(f["turnUserId"], turnLimit)
	a.TurnAssistantID, valid[7] = session.Nullable(f["turnAssistantId"], turnLimit)
	return a, valid == [8]bool{true, true, true, true, true, true, true, true}
}

// EncodeAttempt also refuses an assistant turn without its user turn, which is
// not a recordable attempt.
func EncodeAttempt(attempt Attempt) ([]byte, error) {
	read, ok := readAttempt(attemptValue(attempt))
	if !ok || (read.TurnAssistantID != nil && read.TurnUserID == nil) {
		return nil, Code(attemptCode + "_INVALID")
	}
	return body(attemptCode, attemptKind, "attempt", attemptValue(read))
}

func DecodeAttempt(value any, binding session.Binding) (Attempt, error) {
	f, ok := wrapped(value, attemptKind, "attempt")
	var a Attempt
	if ok {
		a, ok = readAttempt(f["attempt"])
	}
	if !ok {
		return Attempt{}, fault(value, attemptCode)
	}
	if a.Binding != binding {
		return Attempt{}, attemptMismatch
	}
	return a, nil
}
