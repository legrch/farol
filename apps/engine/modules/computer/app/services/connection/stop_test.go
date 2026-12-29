package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestEachStopRecordsWhatItsAskerOwes(t *testing.T) {
	done := capability.ConnectionAnswer{Status: Done}
	for name, row := range map[string]struct {
		by     Stopper
		world  *world
		status Status
		code   string
		calls  []string
	}{
		"owner": {Owner, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped"}},
		"quit": {Quit, &world{stop: done}, Done, "", []string{"resume close", "closed", "stop"}},
		"unconfirmed": {Owner, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"unconfirmed for a client that was left": {Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"renewed": {renewed, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "receipt", "resume stopped"}},
		"renewed for a client that was left": {renewed,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, left: true, stopped: Done}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop renewed", "record stop", "resume stopped"}},
		"the folder flow's, over a connector that ran": {Change,
			&world{stop: done, stopped: Done, state: connector.Process{Running: true}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a client that died": {Change,
			&world{stop: done, stopped: Done, state: connector.Process{Session: connector.Session{Open: true}}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a recovery": {Change,
			&world{stop: done, stopped: Done, state: connector.Process{Starting: true, Recovering: true}}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a resume": {Change, &world{stop: done, stopped: Done, restoring: true}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over none": {Change, &world{stop: done, stopped: Done}, Done, "",
			[]string{"resume stop", "stopping", "stop change", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, unconfirmed": {Change, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"},
			state: connector.Process{Running: true}}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop change", "resume stopped"}},
		"owner stop not recorded": {Owner, &world{stop: done, stopped: Refused}, Unknown, "CONNECTOR_STOP_UNCONFIRMED",
			[]string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over a runtime of unknown outcome, ended": {Owner, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "",
			[]string{"resume stop", "stopping", "stop owner", "settle", "receipt", "resume stopped"}},
		"over a runtime of unknown outcome, not settled": {Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()},
			Unknown, "CONNECTOR_STOP_UNCONFIRMED", []string{"resume stop", "stopping", "stop owner", "settle", "resume stopped"}},
		"over an unconfirmed stop of a runtime of unknown outcome": {Owner,
			&world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"}, document: unknownRuntime()}, Unknown, "U",
			[]string{"resume stop", "stopping", "stop owner", "resume stopped"}},
		"over an effect without a known end": {Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
			document: unknownRuntime(), state: connector.Process{Unresolved: true}},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"over an unknown outcome that no end settles": {Owner, &world{stop: done, stopped: Refused, unsaved: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
			Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", []string{"resume stop", "stopping", "stop owner", "record stop", "resume stopped"}},
		"receipt kept": {Owner, &world{stop: done, stopped: Done, receipts: errors.New("disk")}, Unknown, codeReceipt,
			[]string{"resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped"}},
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
		by    Stopper
		world *world
		want  connector.StopRecord
	}{
		"saved":                                  {Owner, &world{stop: done, stopped: Done}, connector.StopSaved},
		"saved, receipt kept":                    {Owner, &world{stop: done, stopped: Done, receipts: errors.New("disk")}, connector.StopSaved},
		"not saved":                              {Owner, &world{stop: done, stopped: Refused}, connector.StopUnsaved},
		"perhaps saved":                          {Owner, &world{stop: done, stopped: Unknown}, connector.StopUnsaved},
		"renewed, not saved":                     {renewed, &world{stop: done, stopped: Refused}, connector.StopUnsaved},
		"not settled":                            {Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()}, connector.StopUnsaved},
		"unconfirmed":                            {Owner, &world{stop: unknown, stopped: Done}, connector.StopUnsaved},
		"over a client that was left":            {Owner, &world{stop: unknown, left: true, stopped: Done}, connector.StopSaved},
		"over a client that was left, not saved": {Owner, &world{stop: unknown, left: true, stopped: Refused}, connector.StopUnsaved},
		"refused":                                {Owner, &world{stop: capability.ConnectionAnswer{Status: Refused, Code: "R"}}, connector.StopRefused},
		"the folder flow's":                      {Change, &world{stop: done, stopped: Done}, 0},
		"the folder flow's, unsaved":             {Change, &world{stop: done, stopped: Refused}, 0},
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
