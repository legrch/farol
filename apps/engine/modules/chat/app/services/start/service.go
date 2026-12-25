// Package start runs the one-shot start of a consented conversation: resolve the
// configured model, record the explicit account approval, capture the browser
// model and only then admit.
package start

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Service holds no conversation state; the caller owns the operation claim and
// the registry that Admission writes into.
type Service struct {
	resolver client.ModelResolver
	owners   client.AccountOwners
	consent  capability.ModelConsent
	newID    func() (string, error)
}

// Dependencies are chosen by composition. NewID mints the approval ID.
type Dependencies struct {
	Resolver client.ModelResolver
	Owners   client.AccountOwners
	Consent  capability.ModelConsent
	NewID    func() (string, error)
}

func New(d Dependencies) *Service {
	return &Service{resolver: d.Resolver, owners: d.Owners, consent: d.Consent, newID: d.NewID}
}
