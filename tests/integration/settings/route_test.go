package settings_test

import (
	"context"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// routeRow is the kind of a recorded route. No change of the wire saves one.
const routeRow = "codexRoute"

// routed saves a recorded route through the owner's write of it, as its one
// writer does. An input that is no route is nil.
func (d *desktop) routed(input []byte, revision *uint64, now string) run {
	value, err := document.Decode(input)
	if err != nil {
		return nil
	}
	route, err := document.Input(routeRow, value)
	if err != nil {
		return nil
	}
	return func(ctx context.Context) (settingscap.Outcome, error) {
		result := d.service.Route(ctx, route, revision, now)
		if err != nil {
			return settingscap.Outcome{}, err
		}
		return result, nil
	}
}
