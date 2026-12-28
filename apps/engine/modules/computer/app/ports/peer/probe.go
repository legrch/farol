package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CodexProbe has the owner of the tasks check one Codex file. It runs exactly the
// file at that path with that digest, and nothing where another one is there.
type CodexProbe interface {
	// Check answers what it found, or an error where nothing was found. refused is
	// the first schema proof that refused, beside either of them, nil where none
	// did: a file that is stale and a check that failed or was given up refuse none.
	Check(ctx context.Context, chosen settings.Codex) (found settings.Checked, refused *settings.SchemaRefusal, err error)
}
