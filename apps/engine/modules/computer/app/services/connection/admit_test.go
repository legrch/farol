package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestACheckIsAdmittedForTheReadyRuntimeAlone(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		document *document.Object
		asked    string
		want     string
	}{
		"ready":               {runs("ready"), "run", ""},
		"unknown":             {runs("outcome_unknown"), "run", "CONNECTOR_APP_VERIFICATION_NOT_READY"},
		"none":                {saved("tunnel"), "", "CONNECTOR_APP_VERIFICATION_NOT_READY"},
		"another was shown":   {runs("ready"), "old", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
		"unreadable settings": {unreadable(), "run", "SETTINGS_UNAVAILABLE"},
	} {
		s := serve(t, &world{document: row.document})
		got, err := s.Admit(ctx, AdmitQuery{Runtime: row.asked})
		if err != nil || got.Refused != row.want || s.begunChecks() != 0 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}
