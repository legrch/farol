package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// codexSource is who a row about a check of Codex says it is of.
const codexSource = "Codex"

// Codex is the log as the owner of the settings tells it what a check of the
// chosen Codex refused. A row that cannot be written is left out and counted.
type Codex struct{ rows }

var _ capability.CodexLog = (*Codex)(nil)

// NewCodex writes over the one log of this backend.
func NewCodex(log *Lifetime, now func() time.Time) *Codex { return &Codex{newRows(log, now)} }

// Refused writes the row of the proof that refused. Its kind names the proof.
func (c *Codex) Refused(ctx context.Context, refusal settings.SchemaRefusal, took time.Duration) {
	c.write(ctx, codexSource, "host.codex-"+refusal.Proof+"-schema", audit.SchemaRefused(refusal.Code), refusal.Code, took, nil)
}
