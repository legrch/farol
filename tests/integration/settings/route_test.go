package settings_test

import (
	"context"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// routeRow marks historical settings fixtures.
const routeRow = "savedRoute"

// routed replays legacy rows so later host checks and clears see the original
// profile. The file comparison in the trace marks a committed write.
func (d *desktop) routed(input []byte) run {
	if len(d.step.E) == 0 {
		return func(context.Context) (settingscap.Outcome, error) {
			return settingscap.Outcome{
				Status: settingscap.Refused,
				Code:   "SETTINGS_INPUT_INVALID",
			}, nil
		}
	}
	value, err := document.Decode(input)
	if err != nil {
		d.t.Fatal(err)
	}
	return d.makes(request.Change{Edit: func(held *document.Object) (*document.Object, error) {
		next := held.With("nativeHosts.taskRoute", value).With("revision", held.Count("revision")+1)
		return document.Parse(next)
	}})
}
