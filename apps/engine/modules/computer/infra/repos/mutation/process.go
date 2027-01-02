package mutation

import (
	"bytes"
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type connectorProcessReservation struct {
	repository *Repo
	scope      process.ConnectorScope
}

var _ repoport.ProcessReservation = (*connectorProcessReservation)(nil)

// ConnectorProcessReservation retains scalar correlation only, with no IO.
// Reserve shares this repository's lock, storage, fence and Close lifetime.
func (r *Repo) ConnectorProcessReservation(scope process.ConnectorScope) (repoport.ProcessReservation, error) {
	if !document.ValidProcessScope(scope) {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	if r == nil {
		return nil, fault.Unavailable()
	}
	return &connectorProcessReservation{
		repository: r,
		scope:      scope,
	}, nil
}

func (a *connectorProcessReservation) ReserveProcess(ctx context.Context, intent process.Intent) (*repoport.ProcessReceipt, error) {
	if a == nil {
		return nil, fault.Unavailable()
	}
	// Validate every value before even checking the injected storage.
	raw, err := document.EncodeProcess(a.scope, intent)
	if err != nil {
		return nil, err
	}
	key, err := document.RecordKey(document.ProcessIdentity(a.scope, intent.OperationID))
	if err != nil {
		return nil, err
	}
	r := a.repository
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	observed, err := r.disk.Read(key)
	if err != nil {
		return nil, fault.Unavailable()
	}
	if observed != nil {
		receipt, err := a.existing(ctx, raw, observed)
		if err != nil {
			err = errors.Join(err, repoport.ErrOperationRecorded)
		}
		return receipt, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	err = r.disk.Create(key, bytes.Clone(raw))
	if errors.Is(err, fault.ErrExists) {
		// The racing writer owns any fresh permit, even for identical bytes.
		observed, err = r.disk.Read(key)
		if err != nil || observed == nil || ctx.Err() != nil || r.disk.Check() != nil {
			r.fenced = true
			return nil, fault.Unknown()
		}
		_, original, decodeErr := document.DecodeProcess(observed)
		if decodeErr != nil || ctx.Err() != nil || r.disk.Check() != nil {
			r.fenced = true
			return nil, fault.Unknown()
		}
		if !bytes.Equal(raw, observed) {
			return nil, fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
		}
		return &repoport.ProcessReceipt{
			Status: repoport.Existing,
			Intent: original,
		}, nil
	}
	if err != nil || ctx.Err() != nil || r.disk.Check() != nil {
		r.fenced = true
		return nil, fault.Unknown()
	}
	observed, err = r.disk.Read(key)
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.Check() != nil {
		r.fenced = true
		return nil, fault.Unknown()
	}
	// Exact readback of validated canonical bytes; preserve the original time value.
	return &repoport.ProcessReceipt{
		Status: repoport.Reserved,
		Intent: intent,
	}, nil
}

func (a *connectorProcessReservation) existing(ctx context.Context, expected, observed []byte) (*repoport.ProcessReceipt, error) {
	_, intent, err := document.DecodeProcess(observed)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(expected, observed) {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if err = a.repository.ready(ctx); err != nil {
		return nil, err
	}
	return &repoport.ProcessReceipt{
		Status: repoport.Existing,
		Intent: intent,
	}, nil
}
