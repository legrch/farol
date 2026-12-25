package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// IntentRoot is the root publication state as read intents use it. The
// composition root owns its gates; each method names what the caller holds.
type IntentRoot interface {
	// Known is the published record; the caller holds the root state gate.
	Known() (connector.Publication, authority.Approval, bool)
	// Unknown is the root's uncertainty; the caller holds the root state gate.
	Unknown() bool
	// Retiring is the root's retirement; the caller holds the effects gate.
	Retiring() bool
	Inactive(uint64) bool
	// Withdrawing is a withdrawal under way, beside which nothing is claimed.
	Withdrawing() bool
	Active(uint64) bool
	Admission(uint64, peer.CurrentTaskAdmission) peer.CurrentTaskAdmission
	Commit(uint64, bool, func()) error
	Poison()
}

// IntentIssuer reissues time under one sealed ceiling.
type IntentIssuer interface {
	Admit(context.Context, authority.Capability) (ExecutionAccessRepository, error)
}

// IntentRoute is the route the composition root selected for one admission.
// Install publishes it and runs only inside the admission's commit.
type IntentRoute struct {
	Access  repo.AccessRepository
	Issuer  IntentIssuer
	Clock   port.Clock
	Install func()
}
