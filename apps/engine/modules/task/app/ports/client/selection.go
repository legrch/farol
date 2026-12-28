package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

type SelectedReader interface {
	ReadSelected(ctx context.Context, includeResult bool) (*codex.SelectedThread, error)
}
