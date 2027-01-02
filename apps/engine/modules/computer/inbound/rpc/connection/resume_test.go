package connection

import (
	"math"
	"testing"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

const resume = "computer.resume.signal"

const launched = `"environment":"e","buildEnvironment":"b","previousRunClean":true,"mayStart":true`

func TestAKindTellsItsOwner(t *testing.T) {
	bare := connectioncap.LaunchCommand{
		Environment:      "e",
		BuildEnvironment: "b",
		PreviousRunClean: true,
		MayStart:         true,
	}
	successor := bare
	successor.Successor, successor.Restarts = true, connector.Restarts{1, math.MaxInt64}
	for name, row := range map[string]struct {
		body string
		want any
	}{
		"launch":      {`{"kind":"launch","launch":{` + launched + `}}`, bare},
		"no-restarts": {`{"kind":"launch","launch":{` + launched + `,"restarts":[]}}`, bare},
		"successor": {`{"kind":"launch","launch":{` + launched + `,"successor":true,"restarts":[{"atMillis":"1"},{"atMillis":"18446744073709551615"}]}}`,
			successor},
		"supersede": {`{"kind":"supersede"}`, superseded{}},
		"close":     {`{"kind":"close"}`, closed{}},
		"answered":  {`{"kind":"answered"}`, commanded{answered: true}},
	} {
		owner := &recorder{}
		answers(t, call(t, served(t, owner), resume, "operation", row.body), `{"status":"done"}`)
		if len(owner.calls) != 1 || owner.calls[0] != row.want || owner.reads != 0 {
			t.Fatal(name, owner.calls)
		}
	}
}

func TestARunAnswersItsCodeAndOutcome(t *testing.T) {
	body := `{"kind":"launch","launch":{` + launched + `}}`
	owner := &recorder{
		outcome: connection.Outcome{
			Status: connectioncap.Unknown,
			Code:   "CODE",
		},
		run: "unknown",
	}
	answers(t, call(t, served(t, owner), resume, "operation", body), `{"status":"unknown","code":"CODE","outcome":"unknown"}`)
}

// The host logs what the launch found of the folders.
func TestALaunchAnswersWhatItFoundOfTheFolders(t *testing.T) {
	for _, row := range []struct {
		found connector.LaunchWithdrawal
		want  string
	}{
		{connector.LaunchWithdrawal{
			Status:    connectioncap.Done,
			Settled:   true,
			Withdrawn: true,
		}, `{"drifts":[],"vanished":0,"withdrawn":true}`},
		{connector.LaunchWithdrawal{
			Status:   connectioncap.Refused,
			Code:     "CODE",
			Drifts:   []folder.Drift{folder.Different, folder.Unmeasured},
			Vanished: 2,
		},
			`{"drifts":["different-object","unmeasured"],"vanished":2,"withdrawn":false,"code":"CODE"}`},
	} {
		owner := &recorder{
			run:     "skipped",
			folders: &row.found,
		}
		answers(t, call(t, served(t, owner), resume, "operation", `{"kind":"launch","launch":{`+launched+`}}`),
			`{"status":"done","outcome":"skipped","folders":`+row.want+`}`)
	}
}

// A kind with another's members, or without its own, is answered and not run.
func TestAKindCarriesItsOwnMembers(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range map[string]string{
		"no-launch":           `{"kind":"launch"}`,
		"a-launch-of-another": `{"kind":"close","launch":{` + launched + `}}`,
	} {
		answers(t, call(t, methods, resume, name, body), `{"status":"refused","code":"SETTINGS_INPUT_INVALID"}`)
	}
	if len(owner.calls) != 0 {
		t.Fatal(owner.calls)
	}
}
