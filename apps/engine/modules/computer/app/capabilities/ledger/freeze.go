package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// FreezeCommand freezes the ledger for retirement. Unknown is the error a
// retirement with an unknown outcome keeps.
type FreezeCommand struct {
	Unknown error
}

// FreezeResult is the retirement the ledger keeps, nil when it is clean.
type FreezeResult struct {
	Retired error
}

// Freeze freezes the ledger for retirement.
func (r *Capability[M, P]) Freeze(ctx context.Context, cmd FreezeCommand) (*FreezeResult, error) {
	return r.ledger.freeze(ctx, cmd)
}

// freeze blocks every later admission before it judges the ledger, in one
// critical section, and keeps that judgement: a second freeze returns it
// unchanged. Pending or unknown publications and memory-only results cannot
// be replaced by a fresh owner, so any of them keeps the outcome unknown.
func (l *book[P]) freeze(_ context.Context, cmd FreezeCommand) (*FreezeResult, error) {
	if cmd.Unknown == nil {
		return nil, errDependencies
	}
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.state.Frozen {
		return &FreezeResult{Retired: l.state.Retired}, nil
	}
	l.state.Frozen = true
	if ledger.Retire(false, l.entries) {
		l.state.Retired = cmd.Unknown
	}
	return &FreezeResult{Retired: l.state.Retired}, nil
}
