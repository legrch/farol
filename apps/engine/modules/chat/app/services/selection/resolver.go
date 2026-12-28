package selection

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Resolver is Resolve behind the model resolver port, over one digester.
type Resolver struct{ Digests client.IntentDigester }

func (r Resolver) Resolve(policy domainselection.TaskPolicy, requested domainselection.ModelRequest, profiles []domainselection.BrowserProfile, accountID string) (*domainselection.Capture, error) {
	return Resolve(r.Digests, policy, requested, profiles, accountID)
}
