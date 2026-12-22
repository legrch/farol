// Package start runs the one-shot start of a consented conversation: resolve the
// configured model, record the explicit account approval, capture the browser
// model and only then admit.
package start

import (
	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
)

// Service holds no conversation state; the caller owns the operation claim and
// the registry that Admission writes into.
type Service struct {
	resolver port.ModelResolver
	owners   port.AccountOwners
	consent  capability.ModelConsent
	newID    func() (string, error)
}

// Dependencies are chosen by composition. NewID mints the approval ID.
type Dependencies struct {
	Resolver port.ModelResolver
	Owners   port.AccountOwners
	Consent  capability.ModelConsent
	NewID    func() (string, error)
}

func New(d Dependencies) *Service {
	return &Service{resolver: d.Resolver, owners: d.Owners, consent: d.Consent, newID: d.NewID}
}
