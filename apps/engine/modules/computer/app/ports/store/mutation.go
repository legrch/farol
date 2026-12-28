package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// FilePolicy has the same trusted snapshot contract as Descriptor.FilePolicy.
type MutationDescriptor struct {
	FilePolicy                    authority.FilePolicy
	WorkspaceID, Root             string
	ApprovedRoot                  port.Root
	DeniedPaths, WriteDeniedPaths []string
}

type MutationRequest struct {
	Workspace MutationDescriptor
	Operation mutation.Operation
	// Private scratch producer only. The caller must retain and close any
	// returned descriptor even when the enclosing attempt returns an error.
	HoldScratchDirectory bool
	// Scratch file producer only; retained descriptor ownership transfers to
	// the caller even if a later outer operation cannot confirm its result.
	HoldScratchFile bool
	// Optional private self-test constraint. When present the native producer
	// must pin this exact previously created parent, refuse missing parents and
	// recheck its physical identity through publication. It grants no authority.
	ScratchParent *mutation.ScratchCleanupBinding
	// Lifetime-local custody must accompany the stored parent identity.
	ScratchDirectoryHold ScratchDirectoryCustody
	// Only scratch edits supply this original file identity. It is enforced by
	// the scratch-capable native producer before the existing guarded swap.
	ScratchExpectedFile *mutation.DirectoryIdentity
	// Scratch edits retain the original file through the guarded swap.
	ScratchPreviousFile ScratchFileCustody
	// Rechecks the SAME selected execution lease, outside owner callbacks.
	// Required before the first directory effect and publication preparation.
	BeforePublish func(context.Context) error
	// Rechecks the same selected owner/lease, generations and exact descriptor,
	// then invokes publish exactly once per call synchronously while ALL
	// current-owner locks remain held through its return. Each call encloses one
	// absent workspace-parent mkdir OR final file publication/verification/undo.
	// Traversal, content preparation, staging, directory sync/open, journal IO and
	// owner reentry stay outside. Errors must be propagated; no effect is retried.
	WithPublication func(context.Context, func() error) error
}

type MutationReceipt struct {
	Operation, RelativePath string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
	Directory               mutation.DirectoryIdentity
	// Physical identity of a successful scratch file publication only. This is
	// an in-memory cleanup witness, not a public or durable mutation receipt.
	ScratchFile      mutation.DirectoryIdentity
	ScratchDirectory ScratchDirectoryCustody
	ScratchFileHold  ScratchFileCustody
}

// Native mutation is one admitted attempt. Cancellation before possible effects
// is a refusal; lost publication acknowledgement or uncertainty after parent
// creation/publication is unknown. One guarded internal undo may settle a swap
// preimage mismatch before reporting; no retry/fallback after unknown/refusal.
// This port is not authority/admission proof. Only WithPublication may run the
// bounded parent mkdir or final native publication under owner locks.
// Confinement still requires native qualification before activation.
type MutableWorkspace interface {
	Mutate(context.Context, MutationRequest) (*MutationReceipt, error)
}

// ScratchBoundMutableWorkspace is implemented only by producers that enforce
// the supplied original scratch parent. The caller still owns admission and
// the whole-run process fence; a generic MutableWorkspace is not enough.
type ScratchBoundMutableWorkspace interface {
	MutateScratch(context.Context, MutationRequest, mutation.ScratchCleanupBinding) (*MutationReceipt, error)
}

// ScratchWorkspace is what the self-test asks of the workspace it writes in: its
// scratch directory, the one file in it, and the removal of both.
type ScratchWorkspace interface {
	MutableWorkspace
	// CreateStagedScratch creates the scratch directory in the stage owner's
	// borrowed descriptor of the given root.
	CreateStagedScratch(context.Context, MutationRequest, int, port.Root) (*MutationReceipt, error)
	ScratchBoundMutableWorkspace
	ScratchCleanupWorkspace
	ScratchFileCleanupWorkspace
}
