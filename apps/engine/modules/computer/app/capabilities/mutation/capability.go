// Package mutation is the engine of one edit: it checks, executes, publishes
// and observes the one selected mutation and nothing else. It has two fronts, a
// connector's under its execution lease and the settings edits' under the
// owner's approval.
package mutation

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// RootID is a composing root as itself. It holds the root's pointer, so it
// compares by identity: a connector of any other root, whatever that one's
// values, is not joined to this owner.
type RootID struct {
	pointer any
}

// RootOf identifies root; none has the zero value.
func RootOf[R any](root *R) RootID {
	if root == nil {
		return RootID{}
	}
	return RootID{root}
}

// Deps are what one root supplies its mutation owner, and what the
// engine of one edit is made of. A function is read when it is called, so the
// identity, approval and clock are the ones the root holds then. The engine
// itself asks for neither ID nor Renew.
type Deps struct {
	ID RootID
	// Identity is the root's identity, which the settings edits are made under.
	Identity func() authority.PublicationIdentity
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew     func(context.Context) error
	Authority func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error)
	// Clock is the root's; Fallback serves a root without one.
	Clock    func() clock.Clock
	Fallback clock.Clock
	// Gate gives each engine a lock of its own.
	Gate func() gate.Gate
	// Writes are the qualified journal and native owners.
	Writes capabilityport.MutationOwners
}

// Complete refuses a root without its own identity, without a function its
// owner calls later or without one of the write owners.
func (r *Deps) Complete(valid func(string) bool) error {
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
func (r *Deps) Ready() bool {
	return r.Writes.Repository != nil && r.Writes.Native != nil && r.Writes.Digester != nil
}

// Serves reports that this is exactly the root id names.
func (r *Deps) Serves(id RootID) bool {
	return id != (RootID{}) && r.ID == id
}

// Held is the identity and the clock the root holds now. An owner that lost its
// root has neither.
func (r *Deps) Held() (authority.PublicationIdentity, clock.Clock) {
	if r.ID == (RootID{}) {
		return authority.PublicationIdentity{}, nil
	}
	return r.Identity(), cmp.Or(r.Clock(), r.Fallback)
}

// Capability is the engine of one edit over the owners of one root.
type Capability struct {
	d Deps
}

var (
	_ capabilityport.MutationEngine = (*Capability)(nil)
	_ capabilityport.SettingsEngine = (*Capability)(nil)
)

// New returns the engine over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

func (c *Capability) clock() clock.Clock {
	return cmp.Or(c.d.Clock(), c.d.Fallback)
}

func invalid() error {
	return authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
}

func storeUnavailable() error {
	return authority.Fail("COMPUTER_MUTATION_STORE_UNAVAILABLE", "operation-store")
}

func unknown(source string) error {
	return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", source)
}

func classify(err error) error {
	var f *domain.AuthorityFailure
	if errors.As(err, &f) {
		return authority.Fail(f.Code, f.Source)
	}
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

func sameDescriptor(a, b clientport.MutationDescriptor) bool {
	return a.FilePolicy == b.FilePolicy && a.WorkspaceID == b.WorkspaceID && a.Root == b.Root && a.ApprovedRoot == b.ApprovedRoot && slices.Equal(a.DeniedPaths, b.DeniedPaths) && slices.Equal(a.WriteDeniedPaths, b.WriteDeniedPaths)
}

type ownerRecords interface {
	Load(context.Context, mutation.Identity) (*mutation.State, error)
}
