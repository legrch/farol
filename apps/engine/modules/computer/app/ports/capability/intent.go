package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

type AdmissionParams struct {
	Fence   uint64
	Current peerport.CurrentTaskAdmission
}

type CommitParams struct {
	Fence    uint64
	Activate bool
	Install  func()
}

// IntentRoot is the root publication state as read intents use it. The
// composition root owns its gates; each method names what the caller holds.
type IntentRoot interface {
	// Known is a copy of the published record, nil without one; the caller holds
	// the root state gate.
	Known() *publication.Known
	// Unknown is the root's uncertainty; the caller holds the root state gate.
	Unknown() bool
	// Retiring is the root's retirement; the caller holds the effects gate.
	Retiring() bool
	Inactive(uint64) bool
	// Withdrawing is a withdrawal under way, beside which nothing is claimed.
	Withdrawing() bool
	Active(uint64) bool
	Admission(AdmissionParams) peerport.CurrentTaskAdmission
	Commit(CommitParams) error
	Poison()
}

// IntentIssuer reissues time under one sealed ceiling.
type IntentIssuer interface {
	Admit(context.Context, authority.Capability) (Execution, error)
}

// IntentRoute is the route the composition root selected for one admission.
// Install publishes it and runs only inside the admission's commit.
type IntentRoute struct {
	Access  repoport.AccessRepository
	Issuer  IntentIssuer
	Clock   clock.Clock
	Install func()
}

type ComposeParams struct {
	Current     peerport.CurrentTaskAdmission
	Participant authority.Participant
	Approval    authority.Approval
}
type IssueParams struct {
	ComposeParams
	Access repoport.AccessRepository
	Clock  clock.Clock
}
type IntentExecution interface {
	Issue(IssueParams) (IntentIssuer, error)
	Route(ComposeParams) (IntentRoute, error)
}

type ExecutionRoot interface {
	Access() repoport.AccessRepository
	Files() clientport.Files
}
