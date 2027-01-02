//go:build !darwin

package signature

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Unsupported is the answer of a platform without the signature tool: nothing
// is proven, so nothing is offered without the owner.
type Unsupported struct{}

// New is that answer.
func New() clientport.Signatures {
	return Unsupported{}
}

// Inspect runs nothing.
func (Unsupported) Inspect(context.Context, string) codex.Inspection {
	return codex.Inspection{Unsupported: true}
}
