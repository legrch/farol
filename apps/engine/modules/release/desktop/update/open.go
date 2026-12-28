package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// open opens the one updater over the ports the desktop has. The open that built
// it answers once initialize ended, or pending at its deadline. The end of the
// pipe is the end of the only way to the desktop: no effect can be performed or
// answered again.
func (a *Adapter) open() envelope.Method {
	return envelope.Method{Concurrent: true, PeerGone: a.lose, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ReleaseUpdateOpen
		if !effect(r, "ReleaseUpdateOpen", &body) {
			return envelope.InvalidRequest()
		}
		bounded, cancel, ok := bound(ctx, r)
		if !ok {
			return envelope.InvalidRequest()
		}
		defer cancel()
		return state(a.lifetime.Open(bounded, owner.OpenCommand{Ports: ports(body.Ports)}))
	}}
}
