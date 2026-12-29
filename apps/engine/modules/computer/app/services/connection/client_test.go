package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestAnotherClientIsJudgedByTheSettingsAndTheRunningOne(t *testing.T) {
	for name, row := range map[string]struct {
		document *document.Object
		running  bool
		probed   bool
		want     string
	}{
		"nothing is open":           {saved("tunnel"), false, true, ""},
		"unknown, before the probe": {runs("outcome_unknown"), true, false, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"running, before the probe": {runs("ready"), true, false, ""},
		"running, after the probe":  {runs("ready"), true, true, "CONNECTOR_STOP_REQUIRED"},
		"unreadable settings":       {unreadable(), false, true, "SETTINGS_UNAVAILABLE"},
	} {
		w := &world{document: row.document}
		w.state.Running = row.running
		got, err := serve(t, w).Client(context.Background(), ClientQuery{Probed: row.probed})
		if err != nil || got.Refused != row.want {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	s := serve(t, &world{})
	s.deps.Records = noRecords{s.deps.Records}
	if got, err := s.Client(context.Background(), ClientQuery{}); err != nil || got.Refused != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got, err)
	}
}

// noRecords shows no document at all.
type noRecords struct{ Records }
