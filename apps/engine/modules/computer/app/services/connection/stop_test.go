package connection

import (
	"context"
	"errors"
	"testing"
	"time"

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
		drain  bool
		calls  []string
	}{
		"owner": {Owner, &world{stop: done, stopped: Done}, Done, "", false,
			[]string{"resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped"}},
		"update": {Update, &world{stop: done, stopped: Done}, Done, "", true,
			[]string{"resume stop", "stopping", "stop update", "record update", "commands", "resume stopped"}},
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
		"the folder flow's, over a connector that ran": {Change,
			&world{stop: done, stopped: Done, state: capability.ConnectionState{Running: true}}, Done, "", false,
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a client that died": {Change,
			&world{stop: done, stopped: Done, state: capability.ConnectionState{Session: connector.Session{Open: true}}}, Done, "", false,
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a recovery": {Change,
			&world{stop: done, stopped: Done, state: capability.ConnectionState{Starting: true, Recovering: true}}, Done, "", false,
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over a resume": {Change, &world{stop: done, stopped: Done, restoring: true}, Done, "", false,
			[]string{"resume stop", "stopping", "stop change", "ended", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, over none": {Change, &world{stop: done, stopped: Done}, Done, "", false,
			[]string{"resume stop", "stopping", "stop change", "record stop", "receipt", "resume stopped"}},
		"the folder flow's, unconfirmed": {Change, &world{stop: capability.ConnectionAnswer{Status: Unknown, Code: "U"},
			state: capability.ConnectionState{Running: true}}, Unknown, "U", false,
			[]string{"resume stop", "stopping", "stop change", "resume stopped"}},
		"not recorded": {Update, &world{stop: done, stopped: Refused}, Unknown, "CONNECTOR_STOP_UNCONFIRMED", false,
			[]string{"resume stop", "stopping", "stop update", "record update", "resume stopped"}},
		"over a runtime of unknown outcome, ended": {Owner, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "", false,
			[]string{"resume stop", "stopping", "stop owner", "settle", "receipt", "resume stopped"}},
		"over a runtime of unknown outcome, ended by an update": {Update, &world{stop: done, stopped: Done, document: unknownRuntime()}, Done, "", true,
			[]string{"resume stop", "stopping", "stop update", "settle", "commands", "resume stopped"}},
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

// The connector's commands end by themselves once an update stopped it. A Quit puts
// its update off where that is not confirmed in time; nothing else does.
func TestTheStopOfAnUpdateWaitsForTheCommands(t *testing.T) {
	for name, row := range map[string]struct {
		commands, quitting bool
		limit              time.Duration
		status             Status
		code               string
	}{
		"ended":                        {limit: time.Minute, status: Done},
		"ended at Quit":                {quitting: true, limit: time.Minute, status: Done},
		"left at Quit":                 {commands: true, quitting: true, limit: time.Minute, status: Unknown, code: "CONNECTOR_STOP_UNCONFIRMED"},
		"left at the end of a Quit":    {commands: true, quitting: true, limit: time.Second, status: Unknown, code: "CONNECTOR_STOP_UNCONFIRMED"},
		"left, the owner restores one": {commands: true, limit: time.Minute, status: Done},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, commands: row.commands, quitting: row.quitting}
			s := serve(t, w)
			ctx, cancel := context.WithTimeout(context.Background(), row.limit)
			defer cancel()
			latest, _ := ctx.Deadline()
			if bound := time.Now().Add(commandsEnd); bound.Before(latest) {
				latest = bound.Add(time.Second)
			}
			got, err := s.Stop(ctx, StopCommand{By: Update})
			// The connection is owed back in any case.
			if err != nil || got.Status != row.status || got.Code != row.code || got.Drain == "" {
				t.Fatal(got, err)
			}
			if w.waits.IsZero() || w.waits.After(latest) {
				t.Fatal("the wait ends", w.waits, "and not by", latest)
			}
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
		want  capability.StopRecord
	}{
		"saved":                                  {Owner, &world{stop: done, stopped: Done}, capability.StopSaved},
		"saved, receipt kept":                    {Owner, &world{stop: done, stopped: Done, receipts: errors.New("disk")}, capability.StopSaved},
		"not saved":                              {Owner, &world{stop: done, stopped: Refused}, capability.StopUnsaved},
		"perhaps saved":                          {Owner, &world{stop: done, stopped: Unknown}, capability.StopUnsaved},
		"renewed, not saved":                     {Renewed, &world{stop: done, stopped: Refused}, capability.StopUnsaved},
		"not settled":                            {Owner, &world{stop: done, stopped: Refused, document: unknownRuntime()}, capability.StopUnsaved},
		"unconfirmed":                            {Owner, &world{stop: unknown, stopped: Done}, capability.StopUnsaved},
		"over a client that was left":            {Owner, &world{stop: unknown, left: true, stopped: Done}, capability.StopSaved},
		"over a client that was left, not saved": {Owner, &world{stop: unknown, left: true, stopped: Refused}, capability.StopUnsaved},
		"refused":                                {Owner, &world{stop: capability.ConnectionAnswer{Status: Refused, Code: "R"}}, capability.StopRefused},
		"the folder flow's":                      {Change, &world{stop: done, stopped: Done}, 0},
		"the folder flow's, unsaved":             {Change, &world{stop: done, stopped: Refused}, 0},
		"an update's":                            {Update, &world{stop: done, stopped: Done}, 0},
		"an update's, unsaved":                   {Update, &world{stop: done, stopped: Refused}, 0},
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
func (w *world) told(t *testing.T, want capability.StopRecord) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.record != want {
		t.Fatalf("the resume was told %d, want %d", w.record, want)
	}
}
