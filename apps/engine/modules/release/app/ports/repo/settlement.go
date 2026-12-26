package repo

import (
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settlement"
)

// SettlementRecords keeps what a restart into an update leaves under the update
// root of the profile, in the forms that older releases and the helper read and
// wrote. A record is nil without an error only when there is none. One that is
// damaged is a *delivery.Failure, any other error one that says nothing. An error
// of a write leaves open whether it took place.
type SettlementRecords interface {
	// Ready is the update that was offered, and when its record was written, in
	// milliseconds.
	Ready(root string) (kept *settlement.Kept, written int64, err error)
	// Receipt is that of the last settled update, with its exact content.
	Receipt(root string) (receipt *settlement.Receipt, raw []byte, err error)
	// Restore is that of a way back.
	Restore(root string) (*settlement.Restore, error)
	// Marker is that of a package that may still be unpacked.
	Marker(root string) (*settlement.Marker, error)
	// Journal is that of the helper of this operation; one that names another
	// operation is an error.
	Journal(root string, op release.Operation) (*release.Journal, error)
	// Bound is whether the folder of the operation is private and has the binding
	// of exactly this operation to the slot.
	Bound(root string, op release.Operation, shared bool) bool
	// Entries are the names in the folder of the operation.
	Entries(root string, op release.Operation) ([]string, error)

	// Keep writes the record of the ready update, KeepReceipt that of a settled one.
	Keep(root string, kept settlement.Kept) error
	KeepReceipt(root string, receipt settlement.Receipt, at int64) error
	// KeepRefusal says that the helper of the operation did nothing, KeepExit the
	// same of the helper of a way back.
	KeepRefusal(root string, op release.Operation, code string) error
	KeepExit(root string, restore settlement.Restore) error
	// KeepJournal writes how the operation ended, over the journal that was read or,
	// if there was none, as a new one.
	KeepJournal(root string, read *release.Journal, op release.Operation, phase string) error
	// Archive keeps the exact content of a receipt in the folder of its operation.
	Archive(root string, op release.Operation, raw []byte) error

	// DropCopy removes the copy in the folder of an operation. DropReady and
	// DropRestore remove a record, DropMarker one whose content is still that, in the
	// very root that a cleanup saw.
	DropCopy(root string, op release.Operation) error
	DropReady(root string) error
	DropRestore(root string) error
	DropMarker(root string, marker settlement.Marker, is lease.Place) error
}
