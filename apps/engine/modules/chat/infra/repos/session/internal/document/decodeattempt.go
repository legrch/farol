package document

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	attemptKind     = "context_summary_attempt"
	AttemptCode     = "CONTEXT_SUMMARY_ATTEMPT"
	attemptMismatch = Code("CONTEXT_SUMMARY_ATTEMPT_BINDING_MISMATCH")
)

const (
	urlLimit  = 2048
	turnLimit = 256
)

func readAttempt(value any) (session.Attempt, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "source", "sourceBoundary", "phase", "conversationUrl", "turnUserId", "turnAssistantId")
	if !ok || f["schemaVersion"] != 1.0 {
		return session.Attempt{}, false
	}
	var a session.Attempt
	var valid [8]bool
	a.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	a.Binding, valid[1] = session.ReadBinding(f["binding"])
	source, _ := f["source"].(string)
	a.Source = session.Source(source)
	valid[2] = a.Source.Valid()
	a.SourceBoundary, valid[3] = session.Text(f["sourceBoundary"], identityLimit)
	phase, _ := f["phase"].(string)
	a.Phase = session.Progress(phase)
	valid[4] = a.Phase == session.Prepared || a.Phase == session.PossibleSend || a.Phase == session.SentUnknown
	a.ConversationURL, valid[5] = session.Nullable(f["conversationUrl"], urlLimit)
	a.TurnUserID, valid[6] = session.Nullable(f["turnUserId"], turnLimit)
	a.TurnAssistantID, valid[7] = session.Nullable(f["turnAssistantId"], turnLimit)
	return a, valid == [8]bool{true, true, true, true, true, true, true, true}
}

func DecodeAttempt(value any, binding session.Binding) (session.Attempt, error) {
	f, ok := wrapped(value, attemptKind, "attempt")
	var a session.Attempt
	if ok {
		a, ok = readAttempt(f["attempt"])
	}
	if !ok {
		return session.Attempt{}, fault(value, AttemptCode)
	}
	if a.Binding != binding {
		return session.Attempt{}, attemptMismatch
	}
	return a, nil
}
