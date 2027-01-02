package authority

import (
	"strconv"
	"testing"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

func TestAHoldAnswersWhatItsOwnerSaid(t *testing.T) {
	r := &recorder{}
	methods := served(t, r)
	for i, row := range []struct {
		kind   string
		result authoritysvc.AcquireHoldResult
		want   string
	}{
		{"check", authoritysvc.AcquireHoldResult{
			Status: authoritycap.Done,
			ID:     "hold",
		}, `{"status":"done","id":"hold",` + shownState + `}`},
		{"check", authoritysvc.AcquireHoldResult{
			Status: authoritycap.Refused,
			Code:   "CONNECTOR_ALREADY_RUNNING",
		}, `{"status":"refused","code":"CONNECTOR_ALREADY_RUNNING",` + shownState + `}`},
	} {
		r.hold, r.acquired = row.result, nil
		answers(t, call(t, t.Context(), methods, holdName, "hold-"+strconv.Itoa(i), `{"kind":"`+row.kind+`"}`), row.want)
		if len(r.acquired) != 1 || r.acquired[0].Connection.Done() != t.Context().Done() {
			t.Fatalf("%+v", r.acquired)
		}
	}
}
