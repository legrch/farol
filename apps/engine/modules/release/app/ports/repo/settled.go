package repo

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
)

// SettlementRecords keeps what a restart into an update leaves under the update
// root of the profile, in the forms that older releases and the helper read and
// wrote. A record is nil without an error only when there is none. One that is
// damaged is a *delivery.Failure, any other error one that says nothing. An error
// of a write leaves open whether it took place.
type SettlementRecords interface {
	// Ready is the update that was offered, and its record.
	Ready(root string) (kept *settled.Kept, record settled.Record, err error)
	// Receipt is that of the last settled update, with its exact content.
	Receipt(root string) (receipt *settled.Receipt, raw []byte, err error)
	// Restore is that of a way back.
	Restore(root string) (*settled.Restore, error)
	// Marker is that of a package that may still be unpacked.
	Marker(root string) (*settled.Marker, error)
	// Journal is that of the helper of this operation; one that names another
	// operation is an error.
	Journal(root string, op release.Operation) (*release.Journal, error)
	// Allocate creates a new private operation directory and publishes its binding once.
	Allocate(ctx context.Context, root string, op release.Operation, shared bool, current func() bool) (*delivery.Identity, error)
	// Bound is whether the folder of the operation is private and has the binding
	// of exactly this operation to the slot.
	Bound(root string, op release.Operation, shared bool) bool
	// Staged checks the prepared application, its mode and its binding together.
	Staged(root string, op release.Operation, shared bool, expected delivery.Identity, how settled.Removal) bool
	// MatchingRefusal verifies the exact operation and terminal reason.
	MatchingRefusal(root string, op release.Operation, reason string) bool
	// Entries are the names in the folder of the operation.
	Entries(root string, op release.Operation) ([]string, error)

	// Refused is whether KeepRefusal, or a Farol before it, left a no-process refusal for a
	// restart into this very build. One that says nothing legible counts as well.
	Refused(root string, target release.Build) (bool, error)

	// Keep replaces the ready record only if its digest is still expected and
	// returns the new digest. KeepReceipt writes the record of a settled update.
	Keep(root string, kept settled.Kept, expected string) (digest string, err error)
	KeepReceipt(root string, receipt settled.Receipt, at int64) error
	// KeepRefusal says that the helper of the operation did nothing, KeepExit the
	// same of the helper of a way back.
	KeepRefusal(root string, op release.Operation, code string) error
	KeepExit(root string, restore settled.Restore) error
	// KeepJournal writes how the operation ended, over the journal that was read or,
	// if there was none, as a new one.
	KeepJournal(root string, read *release.Journal, op release.Operation, phase string) error
	// Archive keeps the exact content of a receipt in the folder of its operation.
	Archive(root string, op release.Operation, raw []byte) error

	// DropCopy removes the copy in the folder of an operation, if the folder is bound
	// to the slot and holds only what may be there while a copy is made. DropReady and
	// DropRestore retire only the original bytes under the claim. DropMarker removes the same marker in the
	// very root that a cleanup saw.
	DropCopy(root string, op release.Operation, shared bool, how settled.Removal, staged *delivery.Identity) error
	DropReady(root, digest string, owner DeliveryOwner) error
	DropRestore(root, digest string, owner DeliveryOwner) error
	DropMarker(root string, marker settled.Marker, is lease.Place) error
}
