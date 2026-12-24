package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// FreezeCommand freezes the ledger for retirement. Unconfirmed reports a
// self-test parent that was live or unconfirmed when it was closed, judged
// before the Gate. Unknown is the error a retirement with an unknown outcome
// keeps.
type FreezeCommand struct {
	Unconfirmed bool
	Unknown     error
}

// FreezeResult is the retirement the ledger keeps, nil when it is clean.
type FreezeResult struct {
	Retired error
}

// Freeze blocks every later admission before it judges the ledger, in one
// critical section, and keeps that judgement: a second Freeze returns it
// unchanged. Pending or unknown publications and memory-only results cannot
// be replaced by a fresh owner, so any of them, or held self-test work,
// keeps the outcome unknown.
func (l *Ledger[P]) Freeze(_ context.Context, cmd FreezeCommand) (*FreezeResult, error) {
	if cmd.Unknown == nil {
		return nil, ErrDependencies
	}
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.state.Frozen {
		return &FreezeResult{Retired: l.state.Retired}, nil
	}
	l.state.Frozen = true
	busy := l.staging.Retire(func(id string) ledger.Entry { return entry(l.lookup(id)) })
	if ledger.Retire(cmd.Unconfirmed || busy, l.entries) {
		l.state.Retired = cmd.Unknown
	}
	return &FreezeResult{Retired: l.state.Retired}, nil
}
