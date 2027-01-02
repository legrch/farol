package claude

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Choices is immutable once published. The grant and the evidence come from
// the same document, even when a check leaves the Computer generation alone.
// A writer pauses a changing projection before save or adoption and restores
// the adopted choices when it releases the turn.
type Choices struct {
	owner      string
	computer   string
	generation uint64
	grant      claude.Grant
	proven     map[string]bool
}

func (c *Capability) choices(d *document.Object) *Choices {
	if d == nil || c.deps.Owner == "" {
		return nil
	}
	grant := settings.Claude(d)
	if !grant.Enabled || !grant.Valid() {
		return nil
	}
	state, ok := settings.Shown(d)
	if !ok {
		return nil
	}
	return &Choices{
		owner:      c.deps.Owner,
		computer:   state.Computer.ComputerID,
		generation: state.Computer.Generation,
		grant:      grant,
		proven:     claude.Sandboxed(state.Computer, state.Step, c.deps.BuildID),
	}
}

func (a *Choices) same(b *Choices) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.owner != b.owner || a.computer != b.computer || a.generation != b.generation ||
		a.grant.Generation != b.grant.Generation || !a.grant.Same(b.grant) || len(a.proven) != len(b.proven) {
		return false
	}
	for id := range a.proven {
		if !b.proven[id] {
			return false
		}
	}
	return true
}
