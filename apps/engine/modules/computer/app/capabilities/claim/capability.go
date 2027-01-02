// Package claim owns the claim set of one backend lifetime: every consumed
// Computer operation ID. It is the one set of its root: every Computer entry
// point, Chat included, claims through the same Capability.
//
// It adds no lock of its own; it takes one injected Gate, the root state Gate
// (R) of the publication service, which builds the claim set over it and
// supplies Revoked. Revoked is read under it, so a revocation and a claim stay
// one serialized decision. The order is R before the ledger's Gate: see
// capabilities/ledger.
package claim

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Deps bind both checks to the shared state lock. The ordinary claim
// bypasses the admission bar and still checks revocation.
type Deps struct {
	Gate    gate.Gate
	Revoked capabilityport.Revocation
	Bar     capabilityport.Verification
}

// Capability is the claim set of one backend lifetime. Nothing is evicted and no
// count refuses a claim: an ID stays claimed until the process exits, so a
// late or lost reply can never mint replacement work. A restart empties it.
type Capability struct {
	gate    gate.Gate
	revoked capabilityport.Revocation
	bar     capabilityport.Verification
	claimed *fence.Fence
}

// errDependencies reports an owner constructed without a required port.
var errDependencies = errors.New("operation: missing dependency")

// New returns an empty claim set over its ports.
func New(d Deps) (*Capability, error) {
	if d.Gate == nil || d.Revoked == nil {
		return nil, errDependencies
	}
	return &Capability{
		gate:    d.Gate,
		revoked: d.Revoked,
		bar:     d.Bar,
		claimed: fence.New(),
	}, nil
}
