package selection

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Resolver is Resolve behind the model resolver port, over one digester.
type Resolver struct{ Digests client.IntentDigester }

func (r Resolver) Resolve(policy client.ModelPolicy, requested client.ModelRequest, profiles []client.BrowserModelProfile, accountID string) (*client.ModelSelectionCapture, error) {
	return Resolve(r.Digests, policy, requested, profiles, accountID)
}
