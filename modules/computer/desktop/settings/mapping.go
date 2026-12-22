package settings

import (
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
)

// PendingToWire maps a retained publication to its wire shape; nil stays nil.
func PendingToWire(p *delivery.Pending) *wire.SettingsStorePending {
	if p == nil {
		return nil
	}
	return &wire.SettingsStorePending{Backend: p.Backend, OperationId: p.OperationID, ProfileId: p.ProfileID, WorkspaceId: p.WorkspaceID, RelativePath: p.RelativePath, ComputerGeneration: strconv.FormatUint(p.ComputerGeneration, 10), BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}
}

// pendingFromWire reads a caller's copy of a retained publication; the delivery
// service judges its values.
func pendingFromWire(p wire.SettingsStorePending) (delivery.Pending, error) {
	generation, err := strconv.ParseUint(p.ComputerGeneration, 10, 64)
	if err != nil {
		return delivery.Pending{}, delivery.ErrInvalid
	}
	return delivery.Pending{Backend: p.Backend, OperationID: p.OperationId, ProfileID: p.ProfileId, WorkspaceID: p.WorkspaceId, RelativePath: p.RelativePath, ComputerGeneration: generation, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}, nil
}
func snapshotToWire(v delivery.Snapshot) wire.SettingsStoreSnapshot {
	return wire.SettingsStoreSnapshot{Revision: strconv.FormatUint(v.Revision, 10), Current: wire.SettingsStoreIdentity{ProfileId: v.Current.ProfileID, OwnerId: v.Current.OwnerID, ComputerId: v.Current.ComputerID, Generation: strconv.FormatUint(v.Current.Generation, 10)}, Pending: PendingToWire(v.Pending), VerificationInvalidated: v.VerificationInvalidated}
}
func changeToWire(v delivery.Change) wire.SettingsStoreChange {
	return wire.SettingsStoreChange{Expected: snapshotToWire(v.Expected), Next: PendingToWire(v.Next), InvalidateVerification: v.InvalidateVerification}
}
func snapshotFromWire(v wire.SettingsStoreSnapshot) (delivery.Snapshot, error) {
	positive := func(value string) (uint64, error) {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || n > 9007199254740991 {
			return 0, errExchange
		}
		return n, nil
	}
	revision, err := positive(v.Revision)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	generation, err := positive(v.Current.Generation)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	snapshot := delivery.Snapshot{Revision: revision, Current: delivery.Identity{ProfileID: v.Current.ProfileId, OwnerID: v.Current.OwnerId, ComputerID: v.Current.ComputerId, Generation: generation}, VerificationInvalidated: v.VerificationInvalidated}
	if p := v.Pending; p != nil {
		generation, err := positive(p.ComputerGeneration)
		if err != nil {
			return delivery.Snapshot{}, err
		}
		snapshot.Pending = &delivery.Pending{Backend: p.Backend, OperationID: p.OperationId, ProfileID: p.ProfileId, WorkspaceID: p.WorkspaceId, RelativePath: p.RelativePath, ComputerGeneration: generation, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}
	}
	return snapshot, nil
}
