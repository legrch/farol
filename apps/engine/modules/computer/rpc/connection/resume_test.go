package connection

import (
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const resume = "computer.resume.signal"

const launched = `"environment":"e","buildEnvironment":"b","previousRunClean":true,"settled":true`

func TestAKindTellsItsOwner(t *testing.T) {
	bare := capability.ConnectionLaunch{Environment: "e", BuildEnvironment: "b", PreviousRunClean: true, Settled: true}
	successor := bare
	successor.Successor = true
	for name, row := range map[string]struct {
		body string
		want any
	}{
		"launch":      {`{"kind":"launch","launch":{` + launched + `}}`, service.LaunchCommand{ConnectionLaunch: bare}},
		"no-restarts": {`{"kind":"launch","launch":{` + launched + `,"restarts":[]}}`, service.LaunchCommand{ConnectionLaunch: bare}},
		"successor": {`{"kind":"launch","launch":{` + launched + `,"successor":true,"restarts":[{"atMillis":"1"},{"atMillis":"18446744073709551615"}]}}`,
			service.LaunchCommand{ConnectionLaunch: successor, Restarts: connector.Restarts{1, math.MaxInt64}}},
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
