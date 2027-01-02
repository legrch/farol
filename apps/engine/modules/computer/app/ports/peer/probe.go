package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
)

type CheckResult struct {
	Found   proof.Checked
	Refused *proof.SchemaRefusal
}

// CodexProbe has the owner of the tasks check one Codex file. It runs what the name
// leads to and, where the pick says which file that has to be, nothing else.
type CodexProbe interface {
	// Check returns what it found or a *settings.CodexFailure. A result beside
	// an error carries the first schema refusal. A stale file or an abandoned
	// check has no schema refusal.
	Check(ctx context.Context, pick proof.CodexPick) (*CheckResult, error)
}
