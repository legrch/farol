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

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Gate is the lock of one engine.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are what the engine of one edit is made of. A function is read
// at the call.
type Dependencies struct {
	// Writes are the qualified journal and native owners.
	Writes capability.MutationOwners
	// Gate gives each engine a lock of its own.
	Gate func() Gate
	// Identity is the root's identity, which the settings edits are made under.
	Identity func() authority.PublicationIdentity
	// Authority resolves the settings authority of a publication.
	Authority func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error)
	// Clock is the root's; Fallback serves a root without one.
	Clock    func() port.Clock
	Fallback port.Clock
}

// Capability is the engine of one edit over the owners of one root.
type Capability struct{ d Dependencies }

var (
	_ capability.MutationEngine = (*Capability)(nil)
	_ capability.SettingsEngine = (*Capability)(nil)
)

// New returns the engine over d.
func New(d Dependencies) *Capability { return &Capability{d: d} }

func (c *Capability) clock() port.Clock { return cmp.Or(c.d.Clock(), c.d.Fallback) }

func invalid() error { return authority.Fail("COMPUTER_INVALID_REQUEST", "contract") }

func storeUnavailable() error {
	return authority.Fail("COMPUTER_MUTATION_STORE_UNAVAILABLE", "operation-store")
}

func unknown(source string) error {
	return authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", source)
}

func classify(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) {
		return authority.Fail(f.Code, f.Source)
	}
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

func sameDescriptor(a, b store.MutationDescriptor) bool {
	return a.FilePolicy == b.FilePolicy && a.WorkspaceID == b.WorkspaceID && a.Root == b.Root && a.ApprovedRoot == b.ApprovedRoot && slices.Equal(a.DeniedPaths, b.DeniedPaths) && slices.Equal(a.WriteDeniedPaths, b.WriteDeniedPaths)
}

type ownerRecords interface {
	Load(context.Context, state.Identity) (*state.State, error)
}
