// Package consent holds the account consent of a conversation: the explicit
// approval and the model captured under it guard every Send's final disclosure.
package consent

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Capability is the consent mechanism of Chat. It holds only the account-scoped
// model policy: no conversation, grant or capture, so any number of
// conversations share one.
type Capability struct {
	models clientport.BrowserModels
}

// The roles the start of a conversation asks of the capability.
var (
	_ capabilityport.ModelConsent        = (*Capability)(nil)
	_ capabilityport.ConversationConsent = (*Capability)(nil)
)

// New serves captures from the given account-scoped model policy.
func New(models clientport.BrowserModels) *Capability {
	return &Capability{models: models}
}
