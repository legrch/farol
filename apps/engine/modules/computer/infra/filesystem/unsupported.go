//go:build !darwin && !linux

package filesystem

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// No weak rename fallback or native mutation qualification exists elsewhere.
func nativeMutationFS() mutationFS { return nil }

func (*Mutable) RemoveEmptyScratch(context.Context, store.ScratchCleanupRequest) error {
	return refusal("WORKSPACE_PATH_REFUSED")
}

func (*Mutable) RemoveScratchFile(context.Context, store.ScratchFileCleanupRequest) error {
	return refusal("WORKSPACE_PATH_REFUSED")
}

// Unsupported platforms do not perform a staging effect.
func (*Mutable) CreateStagedScratch(context.Context, store.MutationRequest, int, port.Root) (*store.MutationReceipt, error) {
	return nil, refusal("WORKSPACE_PATH_REFUSED")
}
