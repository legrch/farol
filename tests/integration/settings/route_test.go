package settings_test

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// routeRow is the kind of a recorded route. No change of the wire saves one.
const routeRow = "codexRoute"

// routed saves a recorded route through the owner's write of it, as its one
// writer does. An input that is no route is nil.
func (d *desktop) routed(input []byte, revision *uint64, now string) policy.Run {
	value, err := document.Decode(input)
	if err != nil {
		return nil
	}
	route, err := document.Input(routeRow, value)
	if err != nil {
		return nil
	}
	return func(ctx context.Context, _ policy.Writes) (service.Outcome, error) {
		result, err := d.service.Route(ctx, service.RouteCommand{Route: route, Revision: revision, Now: now})
		if err != nil {
			return service.Outcome{}, err
		}
		return result.Outcome, nil
	}
}

// unsuperseding clears as the recorded desktop did: without a route it saves the
// same revision.
type unsuperseding struct{ d *desktop }

func (u unsuperseding) Change(ctx context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	command.Supersedes = false
	return u.d.service.Change(ctx, command)
}
