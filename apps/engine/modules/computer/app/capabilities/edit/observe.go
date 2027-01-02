package edit

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Observe reads the outcome of one original edit without repeating it. The
// record's retained observer answers; without a record a read-only observer
// rejoins the journal. A durable terminal settles the record.
func (e *Capability) Observe(ctx context.Context, params capabilityport.SettingsEditsObserveParams) (*mutation.Outcome, error) {
	in := params.Observation

	operation, generation := params.Selected.OperationID, params.Selected.ComputerGeneration
	if !e.open(ctx) || !identity.OperationID(operation) || !identity.OperationID(in.WorkspaceID) || !bounded(in.RelativePath, 1, pathBytes) || generation > mutation.MaxSafeInteger {
		return nil, invalid()
	}
	edit := ledger.Edit{
		Workspace:  in.WorkspaceID,
		Path:       in.RelativePath,
		Generation: generation,
	}
	record, err := e.d.Ledger.ReadEdit(ctx, repoport.EditParams{
		Operation: operation,
		Edit:      edit,
	})
	if err != nil || record.Read == ledger.SettingsCrossed {
		return nil, invalid()
	}
	if record.Read == ledger.SettingsPending {
		return nil, inProgress()
	}
	observer := record.Observer
	if observer == nil {
		// A record without an observer ended before its engine: its retained
		// failure is the whole outcome.
		if record.Found {
			return nil, record.Failure
		}
		// Rejoin observes the exact original identity only. No current write
		// publication, lease or original mutation text is required.
		if observer, err = e.d.Engine.SettingsEngine().Reader(capabilityport.ReaderParams{
			Operation:  operation,
			Generation: generation,
		}); err != nil {
			return nil, err
		}
	}
	out, err := observer.ObserveEdit(ctx, repoport.SettingsObservation{
		OperationID: operation,
		Workspace:   in.WorkspaceID,
		Path:        in.RelativePath,
		Generation:  generation,
	})
	out, err = disclosed(mutation.Asked{
		OperationID:        operation,
		WorkspaceID:        in.WorkspaceID,
		RelativePath:       in.RelativePath,
		ComputerGeneration: generation,
	}, out, err)
	if err != nil {
		return nil, err
	}
	if record.Found && out.Settled() {
		_ = e.d.Ledger.SettleEdit(ctx, repoport.EditParams{
			Operation: operation,
			Edit:      edit,
		})
	}
	return out, nil
}

func inProgress() error {
	return authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
}
