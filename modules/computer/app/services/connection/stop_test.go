package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
)

func TestEachStopRecordsWhatItsAskerOwes(t *testing.T) {
	done := capability.ConnectionAnswer{Status: Done}
	for name, row := range map[string]struct {
		by     Stopper
		world  *world
		status Status
		code   string
		drain  bool
		calls  []string
	}{
		"owner": {Owner, &world{stop: done, stopped: Done}, Done, "", false,
			[]string{"resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped"}},
		"update": {Update, &world{stop: done, stopped: Done}, Done, "", true,
			[]string{"resume stop", "stopping", "stop update", "record update", "resume stopped"}},
		"quit": {Quit, &world{stop: done}, Done, "", false, []string{"resume close", "closed", "stop"}},
		"unconfirmed": {Owner, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"not recorded": {Update, &world{stop: done, stopped: Refused}, Unknown, "CONNECTOR_STOP_UNCONFIRMED", false,
			[]string{"resume stop", "stopping", "stop update", "record update", "resume stopped"}},
		"over a runtime of unknown outcome": {Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", false, []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"receipt kept": {Owner, &world{stop: done, stopped: Done, receipts: errors.New("disk")}, Unknown, codeReceipt, false,
			[]string{"resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := row.world
			s := serve(t, w)
			got, err := s.Stop(context.Background(), StopCommand{By: row.by})
			if err != nil || got.Status != row.status || got.Code != row.code || (got.Drain != "") != row.drain {
				t.Fatal(got, err)
			}
			expect(t, w, row.calls...)
		})
	}
}
