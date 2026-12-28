package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// What the ports of the neighbours share: each of them is answered by a type of
// its own, named for who asks.

// presented is the document the owner shows, nil where it shows none.
func presented(ctx context.Context, s *Service) *document.Object {
	shown, err := s.Snapshot(ctx, SnapshotQuery{})
	if err != nil {
		return nil
	}
	return shown.Document
}

// stamp is a moment as the saved settings spell it.
func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

var recorded = map[Status]capability.RecordStatus{
	Done: capability.RecordDone, Refused: capability.RecordRefused, Unknown: capability.RecordUnknown,
}

// unanswered is a call the owner answered nothing to. It answers every outcome
// as a result, so no answer says nothing about the file.
var unanswered = capability.Recorded{Status: capability.RecordUnknown, Code: codeWriteFailed}

// said is the owner's answer as a neighbour records it.
func said(outcome Outcome) capability.Recorded {
	status, known := recorded[outcome.Status]
	if !known {
		status = capability.RecordUnknown
	}
	return capability.Recorded{Status: status, Code: outcome.Code, Document: outcome.Document}
}

// sourced is said with what a credential settlement found, which the records of
// the key and of the folders carry.
func sourced(outcome Outcome) capability.Recorded {
	out := said(outcome)
	out.SourceChanged = outcome.SourceChanged
	return out
}

// made has the owner make one change and answers it as answer reads it.
func made(ctx context.Context, s *Service, command ChangeCommand, answer func(Outcome) capability.Recorded) capability.Recorded {
	result, err := s.Change(ctx, command)
	if err != nil {
		return unanswered
	}
	return answer(result.Outcome)
}
