package edit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ObserveQuery is the exact original identity to observe.
type ObserveQuery struct {
	OperationID, Workspace, Path string
	Generation                   uint64
}

// ObserveResult is the disclosed response, nil when there is none.
type ObserveResult struct{ Response any }

// Observe reads the outcome of one original edit without repeating it. The
// record's retained observer answers; without a record a read-only observer
// rejoins the journal. A durable terminal settles the record.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	edit := ledger.Edit{Workspace: q.Workspace, Path: q.Path, Generation: q.Generation}
	record, err := s.d.Ledger.ReadEdit(ctx, q.OperationID, edit)
	if err != nil || record.Read == ledger.SettingsCrossed {
		return nil, s.d.Invalid()
	}
	if record.Read == ledger.SettingsPending {
		return nil, s.d.InProgress()
	}
	observer := record.Observer
	if observer == nil {
		// A record without an observer ended before its engine: its retained
		// failure is the whole outcome.
		if record.Found {
			return &ObserveResult{}, record.Failure
		}
		// Rejoin observes the exact original identity only. No current write
		// publication, lease or original mutation text is required.
		if observer, err = s.d.Observer(q.OperationID, q.Generation); err != nil {
			return nil, err
		}
	}
	answer, err := observer.Observe(ctx, repo.SettingsObservation{OperationID: q.OperationID, Workspace: q.Workspace, Path: q.Path, Generation: q.Generation})
	if err != nil {
		return nil, err
	}
	if record.Found && settled(answer, err) {
		_ = s.d.Ledger.SettleEdit(ctx, q.OperationID, edit)
	}
	return &ObserveResult{Response: answer.Response}, nil
}
