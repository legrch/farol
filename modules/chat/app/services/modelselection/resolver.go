package modelselection

import "github.com/legrch/farol/modules/chat/app/port"

// Resolver is Resolve behind the model resolver port, over one digester.
type Resolver struct{ Digests port.IntentDigester }

func (r Resolver) Resolve(policy port.ModelPolicy, requested port.ModelRequest, profiles []port.BrowserModelProfile, accountID string) (*port.ModelSelectionCapture, error) {
	return Resolve(r.Digests, policy, requested, profiles, accountID)
}
