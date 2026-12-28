package selection

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Capability resolves task policies and model requests over one intent digester.
type Capability struct{ digests client.IntentDigester }

// New returns the selection capability that digests intents with digests.
func New(digests client.IntentDigester) *Capability {
	return &Capability{digests: digests}
}
