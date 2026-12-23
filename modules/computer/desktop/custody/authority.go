package custody

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
)

// The desktop keeps the one reservation of a change of the authority and runs
// the connector's admissions. What it alone holds of them travels with a
// request, in that request's context and nowhere else.

type facts struct {
	// reserved: the desktop holds its reservation for the whole call.
	reserved bool
	// running and unresolved are the connector process as the desktop knows it,
	// with the answers lost on the way, which this process cannot see.
	running, unresolved bool
}

type factKey struct{}

func with(ctx context.Context, held facts) context.Context {
	return context.WithValue(ctx, factKey{}, held)
}

func of(ctx context.Context) facts {
	held, _ := ctx.Value(factKey{}).(facts)
	return held
}

// Reservation is the desktop's: a key change is refused unless its request says
// that the desktop holds it until the answer.
type Reservation struct{}

var _ capability.KeyReservation = Reservation{}

// ReserveKeyChange answers from the request. The release is the desktop's.
func (Reservation) ReserveKeyChange(ctx context.Context) (func(), capability.Recorded) {
	if !of(ctx).reserved {
		return nil, capability.Recorded{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	return func() {}, capability.Recorded{}
}

// Process is the connector process: what Go's tunnel owner holds and what the
// request says of it. Either one is enough.
type Process struct{ Tunnel func() client.TunnelState }

var _ capability.ConnectorProcess = Process{}

// Running reports a tunnel that either side still holds.
func (p Process) Running(ctx context.Context) bool { return of(ctx).running || p.Tunnel().Running }

// Unresolved reports an effect whose outcome either side does not know.
func (p Process) Unresolved(ctx context.Context) bool {
	return of(ctx).unresolved || p.Tunnel().Unresolved
}
