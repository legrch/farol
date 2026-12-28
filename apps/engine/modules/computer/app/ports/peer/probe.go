package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CodexProbe has the owner of the tasks check one Codex file. It runs what the name
// leads to and, where the pick says which file that has to be, nothing else.
type CodexProbe interface {
	// Check answers what it found. Its error is a *settings.CodexFailure: nothing was
	// found out. refused is the first schema proof that refused, beside either of
	// them, nil where none did: a file that is stale and a check that failed or was
	// given up refuse none.
	Check(ctx context.Context, pick settings.CodexPick) (found settings.Checked, refused *settings.SchemaRefusal, err error)
}
