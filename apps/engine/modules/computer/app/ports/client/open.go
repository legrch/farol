package client

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// ConnectorRecoveryOrigin is what a recovery Open checks of the closed slot
// it recovers: its binding and publication, the owner and computer it was
// closed under, and the mutation ledger its Close named.
type ConnectorRecoveryOrigin struct {
	Binding     identity.Binding
	Publication identity.Publication
	OwnerID     string
	ComputerID  string
	Ledger      repoport.ConnectorLedger
}

// ConnectorIdentity is the exact identity of this backend lifetime as an Open
// reads it: build, profile, backend generation, owner and computer.
type ConnectorIdentity struct {
	BuildID           string
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	ComputerID        string
}

// ConnectorComposition is what trusted composition selected for connector
// launches: Write when the shared mutation owner is composed, Shell when a
// shell producer is composed with it, and Foreign when the composed ledger
// belongs to another root, which refuses every Open.
type ConnectorComposition struct {
	Write        bool
	Shell        bool
	Foreign      bool
	ShellRefusal domain.NativeRefusalReason
}

// ConnectorHome reports this backend lifetime's identity, composition and
// mutation ledger as they are when called. Ledger is the composed ledger of
// this backend's root, nil when none or when it belongs to another root.
type ConnectorHome interface {
	Identity() ConnectorIdentity
	Composition() ConnectorComposition
	Ledger() repoport.ConnectorLedger
}

// IDs mints fresh opaque identifiers.
type IDs interface {
	NewID() (string, error)
}

// FreshIDs supplies names from a source that always answers a string.
type FreshIDs interface {
	NewID() string
}

type AuthorityObserver interface {
	Observed(string)
}
