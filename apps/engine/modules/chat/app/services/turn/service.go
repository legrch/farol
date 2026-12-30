// Package turn owns the live turns of one Chat owner: their one registry, the
// operations that were spent, the identity of every new turn and the order of a
// consented start.
package turn

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// errDependencies refuses a service without one of its dependencies.
var errDependencies = errors.New("the turn service needs all its dependencies")

// Consent captures the model of an approved start and binds the guard of its
// conversation. Both are asked of one consent, which binds only its own captures.
type Consent interface {
	capability.ModelConsent
	capability.ConversationConsent
}

// Dependencies are chosen by composition; all are required.
type Dependencies struct {
	Conversations capability.Conversations
	// The facts every admitted turn is bound to. Composition has validated them.
	ProfileID, BackendGeneration, OwnerID string

	Resolver client.ModelResolver
	Owners   client.AccountOwners
	Consent  Consent
	// Clock is the account clock of every start.
	Clock client.AccountClock
	// NewID mints handles, tasks, turns, participants and approvals.
	NewID func() (string, error)
	// Gate guards the registry and the spent operations. An admission holds it
	// from its claim to its entry; no step of a turn that is there does.
	Gate domainowner.Gate
}

// Service holds live conversations only: no queue, output, retry policy,
// provider state or restored admission.
type Service struct {
	parts   Dependencies
	entries map[string]*entry
	// used holds every operation ID claimed in this backend lifetime. Nothing is
	// evicted and no count bounds it.
	used *fence.Fence
}

// New is inert: it calls no dependency.
func New(parts Dependencies) (*Service, error) {
	if parts.Conversations == nil || parts.ProfileID == "" || parts.BackendGeneration == "" || parts.OwnerID == "" ||
		parts.Resolver == nil || parts.Owners == nil || parts.Consent == nil || parts.Clock == nil || parts.NewID == nil || parts.Gate == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts, entries: make(map[string]*entry), used: fence.New()}, nil
}
