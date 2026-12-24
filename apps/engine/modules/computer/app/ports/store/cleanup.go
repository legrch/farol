package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ScratchCleanupRequest carries the original immutable creation facts. The
// caller owns journal admission, process exclusion, current authority and the
// terminal result; this value does not supply any of those proofs.
type ScratchCleanupRequest struct {
	Workspace       MutationDescriptor
	Binding         mutation.ScratchCleanupBinding
	BeforePublish   func(context.Context) error
	WithPublication func(context.Context, func() error) error
}

// ScratchCleanupWorkspace performs one already admitted, guarded attempt.
type ScratchCleanupWorkspace interface {
	RemoveEmptyScratch(context.Context, ScratchCleanupRequest) error
}

// ScratchFileCleanupRequest borrows both continuously held descriptors. They
// neither grant authority nor substitute for a durable cleanup admission.
type ScratchFileCleanupRequest struct {
	Workspace       MutationDescriptor
	Inventory       mutation.ScratchFileInventory
	DirectoryHold   ScratchDirectoryCustody
	FileHold        ScratchFileCustody
	BeforePublish   func(context.Context) error
	WithPublication func(context.Context, func() error) error
}

type ScratchFileCleanupWorkspace interface {
	RemoveScratchFile(context.Context, ScratchFileCleanupRequest) error
}
