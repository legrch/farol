package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

// InferenceOptions are the ports of one inference owner, all required.
type InferenceOptions struct {
	Clock       client.InferenceClock
	Deadline    client.InferenceDeadline
	Digester    client.IntentDigester
	Intents     client.InferenceIntents
	Credentials client.InferenceCredentials
	Transport   client.InferenceTransport
	Authority   client.InferenceAuthority
	Ledger      repo.InferenceLedger
	Publication client.InferencePublication
}

// Inference runs one original operation and its ordered history.
type Inference interface {
	Infer(context.Context, inference.Binding, []inference.InputItem) (inference.Outcome, error)
}

// InferenceOwners opens an inference owner over its ports. The composition root
// supplies it, so infrastructure never builds the service itself.
type InferenceOwners interface {
	Open(InferenceOptions) (Inference, error)
}
