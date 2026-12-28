package authority

import (
	"strconv"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

func TestAHoldAnswersWhatItsOwnerSaid(t *testing.T) {
	r := &recorder{}
	methods := served(t, r)
	for i, row := range []struct {
		kind   string
		result service.AcquireResult
		want   string
	}{
		{"update", service.AcquireResult{Status: service.Done, ID: "hold", HandedOff: "some"}, `{"status":"done","id":"hold","handedOff":"some",` + shownState + `}`},
		{"update", service.AcquireResult{Status: service.Refused, Code: "AUTHORITY_CHANGE_IN_PROGRESS",
			Held: service.Held{HeldBy: service.AuthorityChange, Running: "computer.rename"}},
			`{"status":"refused","code":"AUTHORITY_CHANGE_IN_PROGRESS","heldBy":"authority-change","running":"computer.rename",` + shownState + `}`},
		{"check", service.AcquireResult{Status: service.Refused, Code: "CONNECTOR_ALREADY_RUNNING"}, `{"status":"refused","code":"CONNECTOR_ALREADY_RUNNING",` + shownState + `}`},
	} {
		r.hold, r.acquired = row.result, nil
		answers(t, call(t, t.Context(), methods, holdName, "hold-"+strconv.Itoa(i), `{"kind":"`+row.kind+`"}`), row.want)
		if len(r.acquired) != 1 || r.acquired[0].Update != (row.kind == "update") || r.acquired[0].Connection.Done() != t.Context().Done() {
			t.Fatalf("%+v", r.acquired)
		}
	}
}
