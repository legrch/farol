package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Signatures judges a file's code signature. What it cannot prove it leaves
// false.
type Signatures interface {
	Inspect(ctx context.Context, path string) codex.Inspection
}
