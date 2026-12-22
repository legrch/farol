// Package browser holds the passive values and the exchange interface of the
// Chat browser capability. They are consumer-owned values, NOT a wire format:
// the desktop adapter explicitly maps them to the canonical generated schema.
package browser

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/bridge"
)

// Exchange sends exactly one already-bounded command and returns one typed reply.
// Implementations must honor ctx cancellation and DeadlineMillis, bound encoded
// bytes before decoding, and never retry unknown/refused work. Any error returns
// nil Reply. The desktop adapter owns physical request correlation and the inherited mailbox.
type Exchange interface {
	Exchange(context.Context, bridge.Command) (bridge.Reply, error)
}
