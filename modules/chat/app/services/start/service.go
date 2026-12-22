// Package start runs the one-shot start of a consented conversation: resolve the
// configured model, record the explicit account approval, capture the browser
// model and only then admit.
package start

import "github.com/legrch/farol/modules/chat/app/port"

// Service holds no conversation state; the caller owns the operation claim and
// the registry that Admission writes into.
type Service struct {
	resolver port.ModelResolver
	owners   port.AccountOwners
	models   port.BrowserModels
	newID    func() (string, error)
}

// Dependencies are chosen by composition. NewID mints the approval ID.
type Dependencies struct {
	Resolver port.ModelResolver
	Owners   port.AccountOwners
	Models   port.BrowserModels
	NewID    func() (string, error)
}

func New(d Dependencies) *Service {
	return &Service{resolver: d.Resolver, owners: d.Owners, models: d.Models, newID: d.NewID}
}
