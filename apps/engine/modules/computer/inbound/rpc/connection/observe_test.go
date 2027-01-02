package connection

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/pkg/exchange"
)

func TestAnObservationAnswersWhatWasSeen(t *testing.T) {
	bound := identity.Binding{
		BuildID:             "build",
		ProfileID:           "00000000-0000-4000-8000-000000000001",
		BackendGeneration:   "00000000-0000-4000-8000-000000000002",
		RuntimeID:           "00000000-0000-4000-8000-000000000003",
		ConnectorGeneration: "3",
	}
	const named = `"binding":{"buildId":"build","profileId":"00000000-0000-4000-8000-000000000001",` +
		`"backendGeneration":"00000000-0000-4000-8000-000000000002","runtimeId":"00000000-0000-4000-8000-000000000003","connectorGeneration":"3"}`
	owner := &recorder{}
	methods := served(t, owner)
	observed := func() string { return `{"after":"0","deadlineMillis":"` + soon() + `"}` }
	answers(t, call(t, methods, observation, "", observed()), `{"sequence":"0","running":false,"unresolved":false,"starting":false,`+
		`"busy":false,"reserved":false,"restoring":false,"keepsStopping":false,"restarts":[],"reports":[]}`)
	owner.watched = connectioncap.WatchResult{
		Sequence:  7,
		Busy:      true,
		Reserved:  true,
		Restoring: true,
		Folder:    "waiting",
		Earlier:   "closing",
		Process: connector.Process{
			Running:       true,
			Unresolved:    true,
			Starting:      true,
			KeepsStopping: true,
			Runtime:       "runtime",
			Session: connector.Session{
				Binding: bound,
				Ended:   connector.EndedByOwner,
			},
			Restarts: connector.Restarts{5},
		},
		Reports: []connection.Reported{
			{
				Sequence: 1,
				Report: connection.Report{
					Binding:             bound,
					ComputerGeneration:  2,
					ConnectorGeneration: 18446744073709551615,
					Code:                "CODE",
					Disposition:         "disposition",
				},
			},
			{
				Sequence: 2,
				Report: connection.Report{
					Binding: bound,
					Code:    "CODE",
				},
			},
		},
	}
	answers(t, call(t, methods, observation, "", observed()), `{"sequence":"7","running":true,"unresolved":true,"starting":true,`+
		`"busy":true,"reserved":true,"restoring":true,"runtimeGeneration":"runtime","session":{`+named+`,"open":false,"ended":"owner"},`+
		`"folder":"waiting","earlierClient":"closing","keepsStopping":true,"restarts":[{"atMillis":"5"}],"reports":[`+
		`{"sequence":"1",`+named+`,"computerGeneration":"2","connectorGeneration":"18446744073709551615","code":"CODE","disposition":"disposition"},`+
		`{"sequence":"2",`+named+`,"computerGeneration":"0","connectorGeneration":"0","code":"CODE"}]}`)
}

func TestAnObservationWaitsUntilItsDeadline(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	until := time.Now().Add(10 * time.Second).UnixMilli()
	call(t, methods, observation, "", `{"after":"9","deadlineMillis":"`+strconv.FormatInt(until, 10)+`"}`)
	if owner.until.UnixMilli() != until || owner.calls[0] != uint64(9) {
		t.Fatal(owner.until, owner.calls)
	}
	far := strconv.FormatInt(time.Now().Add(exchange.MaxWait+time.Minute).UnixMilli(), 10)
	// The last two are no decimals of the wire.
	for _, body := range []string{`{"after":"0","deadlineMillis":"1"}`, `{"after":"0","deadlineMillis":"` + far + `"}`,
		`{"after":"0","deadlineMillis":"18446744073709551616"}`, `{"after":"18446744073709551616","deadlineMillis":"` + soon() + `"}`} {
		got := call(t, methods, observation, "", body)
		if got.Status != "refused" || got.Code != "invalid_ingress_request" || len(owner.calls) != 1 {
			t.Fatal(body, got)
		}
	}
}

func TestObserveDuringAndAfterARefusedRepair(t *testing.T) {
	owner := &recorder{
		step:    "repair",
		outcome: connection.Outcome{Status: connectioncap.Refused},
	}
	methods := served(t, owner)
	observe := func(outcome string) {
		t.Helper()
		reply := call(t, methods, observation, "", `{"after":"0","deadlineMillis":"`+soon()+`"}`)
		var seen struct {
			Step       string
			Outcome    string
			OwnerStops string
		}
		if err := json.Unmarshal(reply.Data, &seen); err != nil || reply.Status != "ok" || seen.Step != "repair" || seen.Outcome != outcome || (seen.OwnerStops == "1") != (owner.watched.OwnerStops == 1) {
			t.Fatal(err, reply.Status, seen)
		}
	}
	owner.asked = func() {
		owner.asked = nil
		owner.watched = connectioncap.WatchResult{
			Step:     owner.step,
			Busy:     true,
			Sequence: 1,
		}
		observe("")
	}
	made := call(t, methods, connectMethod, "repair", `{"tunnelId":"t","revision":"1","computerId":"desktop"}`)
	if made.Status != "ok" || !strings.Contains(string(made.Data), `"status":"refused"`) {
		t.Fatal(made.Status, string(made.Data))
	}
	owner.watched.Busy = false
	owner.watched.Outcome = owner.outcome.Status
	owner.watched.Sequence++
	observe("refused")
	owner.outcome = connection.Outcome{Status: connectioncap.Done}
	if halted := call(t, methods, stop, "disconnect", `{"kind":"owner"}`); halted.Status != "ok" {
		t.Fatal(halted.Status)
	}
	owner.watched.OwnerStops++
	owner.watched.Sequence++
	observe("refused")
}
