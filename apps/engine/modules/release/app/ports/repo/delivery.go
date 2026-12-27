package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

// DeliveryRecords keeps the records of an update that is brought in, under the
// update root of the profile. The desktop reads the same records, those of older
// releases too. An error leaves open whether a write took place.
type DeliveryRecords interface {
	// Pending is the download that began; nil only when there is no record.
	Pending(root string) (*delivery.Intent, error)
	// PendingRecord preserves the original digest even for earlier encodings.
	PendingRecord(root string) (*delivery.Intent, string, error)
	SettlePair(root, pending, ready string, owner DeliveryOwner) error
	// InterruptPending keeps the record of a download whose folder was removed.
	InterruptPending(root string, intent delivery.Intent, at int64, owner DeliveryOwner, pending, ready string) error
	// Offered is false only when there is no record of a ready update.
	Offered(root string) bool
	// FenceOwned records that an unpacked package could not be removed. A fence that
	// stands already stays as it is.
	FenceOwned(root, handle string, owner DeliveryOwner) error
	// Publisher is what the profile remembers of the publisher of its copies. A
	// record that cannot be read is there all the same.
	Publisher(root string) installdomain.SignedRecords
	// NoRoom is whether an error of these records is that of a full disk.
	NoRoom(error) bool
}

// FreshOffers publishes only when the profile has no previous offer.
type FreshOffers interface {
	ForOwner(DeliveryOwner) FreshOffers
	ReserveNew(root string, next delivery.Intent) error
	OwnedDigest(root string, expected delivery.Intent) string
	OfferNew(root string, ready delivery.Ready, expected delivery.Intent) (string, error)
	SettleNew(root string, expected delivery.Intent, record string, owner DeliveryOwner) error
}

// DeliveryFound is what a name in the update root leads to.
type DeliveryFound struct {
	Identity delivery.Identity
	// Private is whether it is a folder that only this user can enter.
	Private bool
}

// DeliveryOwner guards the lifetime of a single filesystem effect. The
// previous core can still be draining when its successor opens the profile.
type DeliveryOwner interface {
	Current(started *lease.Place) bool
	// Whole is what Claim requires as well: no record is half retired or half
	// exchanged.
	Whole() bool
	Release()
}

// DeliveryFolders keeps the folders of downloads in the update root.
type DeliveryFolders interface {
	// Claim excludes startup recovery and preparation without waiting.
	// It refuses while a record may be half retired or half exchanged.
	Claim(root string) (DeliveryOwner, error)
	// Recover is the claim of a start. It first puts back a record whose
	// retirement an ended process did not finish. Nothing changes once ctx has
	// ended or if root is not the folder where the caller started; nil is any.
	Recover(ctx context.Context, root string, started *lease.Place) (DeliveryOwner, error)
	// Look is nil without an error only when nothing has the name.
	Look(root, name string) (*DeliveryFound, error)
	GuardFolders(owner DeliveryOwner, pending, ready string) PendingFolders
}

// PendingFolders permits changes only while the original intent is current and the
// offer beside it is still the one of the digest ready, empty for none.
type PendingFolders interface {
	// Make makes the folder and says which one it is.
	Make(root, name string) (delivery.Identity, error)
	// Drop removes a folder that is empty, or not there.
	Drop(root, name string) error
	// Retire renames the folder and removes it if it is still that one. One that
	// is not goes back, and is a *delivery.Failure.
	Retire(root, name string, is delivery.Identity) error
	// Remove takes a renamed folder away if it is that one.
	Remove(root, name string, is delivery.Identity) error
}
