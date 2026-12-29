package mutation

import (
	"cmp"
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// RootID is a composing root as itself. It holds the root's pointer, so it
// compares by identity: a connector of any other root, whatever that one's
// values, is not joined to this owner.
type RootID struct{ pointer any }

// RootOf identifies root; none has the zero value.
func RootOf[R any](root *R) RootID {
	if root == nil {
		return RootID{}
	}
	return RootID{root}
}

// Root is what one root supplies its mutation owner. A function is read when it
// is called, so the identity, approval and clock are the ones the root holds
// then.
type Root struct {
	ID       RootID
	Identity func() authority.PublicationIdentity
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew     func(context.Context) error
	Authority func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error)
	// Clock is the root's; Fallback serves a root without one.
	Clock    func() port.Clock
	Fallback port.Clock
	// Gate gives each engine a lock of its own.
	Gate func() Gate
	// Writes are the qualified journal and native owners.
	Writes capability.MutationOwners
}

// Complete refuses a root without its own identity, without a function its
// owner calls later or without one of the write owners.
func (r *Root) Complete(valid func(string) bool) error {
	if r.ID == (RootID{}) || r.Identity == nil || r.Renew == nil || r.Authority == nil || r.Clock == nil || r.Fallback == nil || r.Gate == nil || !r.Ready() {
		return storeUnavailable()
	}
	if id := r.Identity(); !valid(id.ProfileID) || !valid(id.OwnerID) || !valid(id.ComputerID) {
		return storeUnavailable()
	}
	return nil
}

// Ready reports every write owner. The ledger reads this with its lock held, so
// it takes no lock of the root.
func (r *Root) Ready() bool {
	return r.Writes.Repository != nil && r.Writes.Native != nil && r.Writes.Scratch != nil && r.Writes.Digester != nil
}

// Serves reports that this is exactly the root id names.
func (r *Root) Serves(id RootID) bool { return id != (RootID{}) && r.ID == id }

// Held is the identity and the clock the root holds now. An owner that lost its
// root has neither.
func (r *Root) Held() (authority.PublicationIdentity, port.Clock) {
	if r.ID == (RootID{}) {
		return authority.PublicationIdentity{}, nil
	}
	return r.Identity(), cmp.Or(r.Clock(), r.Fallback)
}

// settings is the engine of the edits over this root as it is now.
func (r *Root) Settings() settings {
	id := r.Identity()
	return settings{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID, Authority: r.Authority,
		Repository: r.Writes.Repository, Native: r.Writes.Native, Digester: r.Writes.Digester,
		Gate: r.Gate, Clock: r.Clock(), Fallback: r.Fallback}
}

// Engines are the identity the root holds now and the owner engines of the
// self-test under that same identity: it is asked once for both. An owner that
// lost its root has neither, so the self-test refuses.
func (r *Root) Engines() (authority.PublicationIdentity, capability.SelfTestScratches) {
	if r.ID == (RootID{}) {
		return authority.PublicationIdentity{}, nil
	}
	id := r.Identity()
	return id, SelfTest{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID, Renew: r.Renew, Authority: r.Authority,
		Repository: r.Writes.Repository, Digester: r.Writes.Digester, Gate: r.Gate, Clock: r.Clock(), Fallback: r.Fallback}
}
