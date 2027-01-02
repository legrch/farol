package ledger

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// RecoveryDisposition, ReserveRecovery and ReleaseRecovery are the ledger as
// a closed connector slot's recovery reaches it: repo.ConnectorLedger.
func (r *Capability[M, P]) RecoveryDisposition(ctx context.Context, arg repoport.RecoveryDispositionParams) (ledger.Disposition, error) {
	out, err := r.ledger.recoveryDisposition(ctx, recoveryDispositionQuery{
		Client:   arg.Client,
		Reserved: arg.Reserved,
	})
	if err != nil {
		return "", err
	}
	return out.Disposition, nil
}

// recoveryDispositionQuery asks how settled the ledger is, holding the
// recovery reservation or not.
type recoveryDispositionQuery struct {
	Client   identity.Client
	Reserved bool
}

// recoveryDispositionResult is the ledger's disposition.
type recoveryDispositionResult struct {
	Disposition ledger.Disposition
}

// recoveryDisposition judges the client's records and Settings under the Gate.
func (l *book[P]) recoveryDisposition(_ context.Context, q recoveryDispositionQuery) (*recoveryDispositionResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &recoveryDispositionResult{Disposition: l.disposition(q.Client, q.Reserved)}, nil
}

// disposition judges the ledger. The caller holds the Gate.
func (l *book[P]) disposition(client identity.Client, reserved bool) ledger.Disposition {
	return ledger.Dispose(ledger.Recovery{
		Client:   client,
		Ready:    l.ready.Ready(),
		State:    l.state,
		Reserved: reserved,
	}, l.entries)
}
