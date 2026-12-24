package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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
		"unconfirmed for a client that was left": {Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"renewed": {Renewed, &world{stop: done, stopped: Done}, Done, "", false,
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "receipt", "resume stopped"}},
		"renewed for a client that was left": {Renewed,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"an update's for a client that was left": {Update,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop update", "resume stopped"}},
		"not recorded": {Update, &world{stop: done, stopped: Refused}, Unknown, "CONNECTOR_STOP_UNCONFIRMED", false,
			[]string{"resume stop", "stopping", "stop update", "record update", "resume stopped"}},
		"over a runtime of unknown outcome, ended": {Owner, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "", false,
			[]string{"resume stop", "stopping", "stop owner", "settle", "receipt", "resume stopped"}},
		"over a runtime of unknown outcome, ended by an update": {Update, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "", true,
			[]string{"resume stop", "stopping", "stop update", "settle", "resume stopped"}},
		"over a runtime of unknown outcome, not settled": {Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()},
			Unknown, "CONNECTOR_STOP_UNCONFIRMED", false, []string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over an unconfirmed stop of a runtime of unknown outcome": {Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, document: unknownRuntime()}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"over an effect without a known end": {Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			document: unknownRuntime(), state: capability.ConnectionState{Unresolved: true}},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", false, []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over an unknown outcome that no end settles": {Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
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

// unknownRuntime is the document of a start whose end is not known.
func unknownRuntime() *document.Object {
	return first().With("connectors.secureMcp.runtime",
		document.New(document.Pair{Key: "state", Value: "outcome_unknown"}))
}
