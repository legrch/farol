package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestEachStopRecordsWhatItsAskerOwes(t *testing.T) {
	done := capability.ConnectionAnswer{Status: Done}
	for name, row := range map[string]struct {
		by     connectiondomain.Stopper
		world  *world
		status Status
		code   string
		calls  []string
	}{
		"owner": {connectiondomain.Owner, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"quit": {connectiondomain.Quit, &world{stop: done}, Done, "", []string{"resume close", "closed", "stop"}},
		"unconfirmed": {connectiondomain.Owner, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"unconfirmed for a client that was left": {connectiondomain.Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"renewed": {connectiondomain.Renewed, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"renewed for a client that was left": {connectiondomain.Renewed,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"the folder flow's, over a connector that ran": {connectiondomain.Change,
			&world{stop: done, stopped: Done, state: connector.Process{Running: true}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a client that died": {connectiondomain.Change,
			&world{stop: done, stopped: Done, state: connector.Process{Session: connector.Session{Open: true}}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a recovery": {connectiondomain.Change,
			&world{stop: done, stopped: Done, state: connector.Process{Starting: true, Recovering: true}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over a resume": {connectiondomain.Change, &world{stop: done, stopped: Done, restoring: true}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "resume stopped"}},
		"the folder flow's, over none": {connectiondomain.Change, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "record stop", "resume stopped"}},
		"the folder flow's, unconfirmed": {connectiondomain.Change, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"},
			state: connector.Process{Running: true}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop change", "resume stopped"}},
		"owner stop not recorded": {connectiondomain.Owner, &world{stop: done, stopped: Refused}, Unknown, "CONNECTOR_STOP_UNCONFIRMED",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over a runtime of unknown outcome, ended": {connectiondomain.Owner, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over a runtime of unknown outcome, not settled": {connectiondomain.Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()},
			Unknown, "CONNECTOR_STOP_UNCONFIRMED", []string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over an unconfirmed stop of a runtime of unknown outcome": {connectiondomain.Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, document: unknownRuntime()}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"over an effect without a known end": {connectiondomain.Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			document: unknownRuntime(), state: connector.Process{Unresolved: true}},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over an unknown outcome that no end settles": {connectiondomain.Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := row.world
			s := serve(t, w)
			got, err := s.Stop(context.Background(), StopCommand{By: row.by})
			if err != nil || got.Status != row.status || got.Code != row.code {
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

// Farol's own starts are held by an owner's Stop that the settings did not take,
// so the resume is told of every one of them, however the Stop ended.
func TestTheResumeIsToldWhatTheSettingsTookOfTheOwnersStop(t *testing.T) {
	done, unknown := capability.ConnectionAnswer{Status: Done}, capability.ConnectionAnswer{Status: Unknown, Code: "U"}
	for name, row := range map[string]struct {
		by    connectiondomain.Stopper
		world *world
		want  connector.StopRecord
	}{
		"saved":                                  {connectiondomain.Owner, &world{stop: done, stopped: Done}, connector.StopSaved},
		"not saved":                              {connectiondomain.Owner, &world{stop: done, stopped: Refused}, connector.StopUnsaved},
		"perhaps saved":                          {connectiondomain.Owner, &world{stop: done, stopped: Unknown}, connector.StopUnsaved},
		"renewed, not saved":                     {connectiondomain.Renewed, &world{stop: done, stopped: Refused}, connector.StopUnsaved},
		"not settled":                            {connectiondomain.Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()}, connector.StopUnsaved},
		"unconfirmed":                            {connectiondomain.Owner, &world{stop: unknown, stopped: Done}, connector.StopUnsaved},
		"over a client that was left":            {connectiondomain.Owner, &world{stop: unknown, left: true, stopped: Done}, connector.StopSaved},
		"over a client that was left, not saved": {connectiondomain.Owner, &world{stop: unknown, left: true, stopped: Refused}, connector.StopUnsaved},
		"refused":                                {connectiondomain.Owner, &world{stop: capability.ConnectionAnswer{Status: Refused, Code: "R"}}, connector.StopRefused},
		"the folder flow's":                      {connectiondomain.Change, &world{stop: done, stopped: Done}, 0},
		"the folder flow's, unsaved":             {connectiondomain.Change, &world{stop: done, stopped: Refused}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := serve(t, row.world)
			if _, err := s.Stop(context.Background(), StopCommand{By: row.by}); err != nil {
				t.Fatal(err)
			}
			row.world.told(t, row.want)
		})
	}
}

// told checks what the resume was told last of the owner's Stop.
func (w *world) told(t *testing.T, want connector.StopRecord) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.record != want {
		t.Fatalf("the resume was told %d, want %d", w.record, want)
	}
}
