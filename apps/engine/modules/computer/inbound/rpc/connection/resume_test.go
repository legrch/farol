package connection

import (
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

const resume = "computer.resume.signal"

const launched = `"environment":"e","buildEnvironment":"b","previousRunClean":true,"mayStart":true`

func TestAKindTellsItsOwner(t *testing.T) {
	bare := service.LaunchCommand{Environment: "e", BuildEnvironment: "b", PreviousRunClean: true, MayStart: true}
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
		"calledoff": {`{"kind":"calledoff","drain":"00000000-0000-4000-8000-000000000001"}`,
			service.CalledOffCommand{Drain: "00000000-0000-4000-8000-000000000001"}},
		"supersede": {`{"kind":"supersede"}`, service.SupersedeCommand{}},
		"close":     {`{"kind":"close"}`, service.CloseCommand{}},
		"answered":  {`{"kind":"answered"}`, service.CommandedCommand{Answered: true}},
	} {
		owner := &recorder{}
		answers(t, call(t, served(t, owner), resume, "operation", row.body), `{"status":"done"}`)
		if len(owner.calls) != 1 || owner.calls[0] != row.want || owner.reads != 0 {
			t.Fatal(name, owner.calls)
		}
	}
}

func TestARunAnswersItsCodeAndOutcome(t *testing.T) {
	for _, body := range []string{`{"kind":"launch","launch":{` + launched + `}}`,
		`{"kind":"calledoff","drain":"00000000-0000-4000-8000-000000000001"}`} {
		owner := &recorder{outcome: service.Outcome{Status: service.Unknown, Code: "CODE"}, run: "unknown"}
		answers(t, call(t, served(t, owner), resume, "operation", body), `{"status":"unknown","code":"CODE","outcome":"unknown"}`)
	}
}

// The host logs what the launch found of the folders.
func TestALaunchAnswersWhatItFoundOfTheFolders(t *testing.T) {
	for _, row := range []struct {
		found capability.LaunchWithdrawal
		want  string
	}{
		{capability.LaunchWithdrawal{Status: service.Done, Settled: true, Withdrawn: true}, `{"drifts":[],"vanished":0,"withdrawn":true}`},
		{capability.LaunchWithdrawal{Status: service.Refused, Code: "CODE", Drifts: []folder.Drift{folder.Different, folder.Unmeasured}, Vanished: 2},
			`{"drifts":["different-object","unmeasured"],"vanished":2,"withdrawn":false,"code":"CODE"}`},
	} {
		owner := &recorder{run: "skipped", folders: &row.found}
		answers(t, call(t, served(t, owner), resume, "operation", `{"kind":"launch","launch":{`+launched+`}}`),
			`{"status":"done","outcome":"skipped","folders":`+row.want+`}`)
	}
}

// A kind with another's members, or without its own, is answered and not run.
func TestAKindCarriesItsOwnMembers(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	const drain = `"drain":"00000000-0000-4000-8000-000000000001"`
	for name, body := range map[string]string{
		"no-launch":                 `{"kind":"launch"}`,
		"no-drain":                  `{"kind":"calledoff"}`,
		"a-launch-of-another":       `{"kind":"close","launch":{` + launched + `}}`,
		"a-drain-of-another":        `{"kind":"answered",` + drain + `}`,
		"a-drain-beside-the-launch": `{"kind":"launch",` + drain + `}`,
	} {
		answers(t, call(t, methods, resume, name, body), `{"status":"refused","code":"SETTINGS_INPUT_INVALID"}`)
	}
	if len(owner.calls) != 0 {
		t.Fatal(owner.calls)
	}
}
