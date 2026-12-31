package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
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

var recorded = map[Status]connector.RecordStatus{
	Done: connector.RecordDone, Refused: connector.RecordRefused, Unknown: connector.RecordUnknown,
}

// unanswered is a call the owner answered nothing to. It answers every outcome
// as a result, so no answer says nothing about the file.
var unanswered = connector.Recorded{Status: connector.RecordUnknown, Code: codeWriteFailed}

// said is the owner's answer as a neighbour records it.
func said(outcome Outcome) connector.Recorded {
	status, known := recorded[outcome.Status]
	if !known {
		status = connector.RecordUnknown
	}
	return connector.Recorded{Status: status, Code: outcome.Code, Document: outcome.Document}
}

// sourced is said with what a credential settlement found, which the records of
// the key and of the folders carry.
func sourced(outcome Outcome) connector.Recorded {
	out := said(outcome)
	out.SourceChanged = outcome.SourceChanged
	return out
}

// made has the owner make one change and answers it as answer reads it.
func (s *Service) made(ctx context.Context, change request.Change, answer func(Outcome) connector.Recorded) connector.Recorded {
	result, err := s.Change(ctx, ChangeCommand(change))
	if err != nil {
		return unanswered
	}
	return answer(result.Outcome)
}
