package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryFile is the exact identity of one preserved entry.
type RecoveryFile struct {
	Device, Inode  uint64
	Mode, OwnerUID uint32
	SHA256         [32]byte
}

// RecoveryPreservation is the evidence of one preserved Chat.
type RecoveryPreservation struct {
	Archive         recovery.RecoveryRoot
	NewChat         recovery.RecoveryRoot
	Files           map[string]RecoveryFile
	PendingDigest   [32]byte
	PendingIdentity RecoveryFile
}

// RecoveryRechecks re-verifies each held original Chat claim.
type RecoveryRechecks struct {
	Handoff, Lifecycle, Results func() error
}

// PreparedDigests computes the digests a prepared inspection compares and
// reports.
type PreparedDigests interface {
	// RecordDigest is the canonical digest of one handoff head record.
	RecordDigest(handoff.Record) ([32]byte, error)
	// FilesDigest binds a complete archive inventory, independent of order.
	FilesDigest(map[string]RecoveryFile) ([32]byte, error)
}

// RecoveryArchive preserves an empty Chat and reads the preserved evidence.
type RecoveryArchive interface {
	PreparedDigests
	Preserve(ctx context.Context, in recovery.EmptyRecoveryInput, v recovery.EmptyRecoveryInspection, rechecks RecoveryRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
	Pending(in recovery.PreparedEmptyInput) (RecoveryFile, error)
	Archived(ctx context.Context, in recovery.PreparedEmptyInput) (map[string]RecoveryFile, error)
}
