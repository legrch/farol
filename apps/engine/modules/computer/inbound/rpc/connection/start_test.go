package connection

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/pkg/envelope"
)

// made is an outcome with every member.
func made() connection.Outcome {
	id := strings.Repeat("a", 32)
	return connection.Outcome{
		Status:  connectioncap.Unknown,
		Code:    "CODE",
		RetryAt: time.UnixMilli(1900000600000),
		Gone:    true,
		Attempt: &connection.Attempt{
			RequestID:   id,
			OperationID: id,
			Unknown:     true,
		},
		Evidence: &connection.Evidence{
			RuntimeGeneration:  id,
			ComputerGeneration: 3,
			BuildID:            id,
		},
	}
}

var (
	madeID       = strings.Repeat("a", 32)
	madeAttempt  = `"attempt":{"requestId":"` + madeID + `","operationId":"` + madeID + `","unknown":true}`
	madeEvidence = `"evidence":{"runtimeGeneration":"` + madeID + `","computerGeneration":"3","buildId":"` + madeID + `"}`
)

func TestStartCarriesStopSettlement(t *testing.T) {
	owner := &recorder{outcome: connection.Outcome{
		Status:      connectioncap.Unknown,
		Code:        "CONNECTOR_START_FAILED",
		StopSettles: true,
	}}
	answers(t, call(t, served(t, owner), "computer.connector.start", "pending", `{"kind":"start"}`),
		`{"status":"unknown","code":"CONNECTOR_START_FAILED",`+shownState+`,"stopSettles":true}`)
}

func TestAStartAnswersWhatCameOfIt(t *testing.T) {
	const method = "computer.connector.start"
	owner := &recorder{}
	methods := served(t, owner)
	answers(t, call(t, methods, method, "bare", `{"kind":"start"}`), `{"status":"done",`+shownState+`}`)
	owner.outcome = made()
	answers(t, call(t, methods, method, "full", `{"kind":"repair","resume":false}`),
		`{"status":"unknown","code":"CODE","retryAtMillis":"1900000600000",`+shownState+`,`+madeAttempt+`,`+madeEvidence+`}`)
	answers(t, call(t, methods, method, "flow", `{"kind":"start","resume":true}`),
		`{"status":"unknown","code":"CODE","retryAtMillis":"1900000600000",`+shownState+`,`+madeAttempt+`,`+madeEvidence+`}`)
	owner.outcome = connection.Outcome{
		Status: connectioncap.Refused,
		Code:   "CODE",
	}
	answers(t, call(t, methods, method, "first", `{"kind":"launch"}`), `{"status":"refused","code":"CODE",`+shownState+`}`)
	want := []connectioncap.StartCommand{{}, {Repair: true}, {Resume: true}, {Launch: true}}
	for i, command := range want {
		if owner.calls[i] != command {
			t.Fatal(i, owner.calls[i])
		}
	}
}

// Only a start and the Stop that a page asks can be the folder flow's.
func TestOnlyAStartIsTheFolderFlows(t *testing.T) {
	owner := &recorder{}
	for _, kind := range []string{"repair", "launch"} {
		got := call(t, served(t, owner), "computer.connector.start", "fresh", `{"kind":"`+kind+`","resume":true}`)
		if got.Status != "refused" || got.Code != "invalid_ingress_request" || len(owner.calls) != 0 {
			t.Fatal(kind, got, owner.calls)
		}
	}
}

// A request that ended does not take the answer away.
func TestAnEndedRequestKeepsItsAnswer(t *testing.T) {
	owner := &recorder{}
	ended, end := context.WithCancel(context.Background())
	end()
	state, err := New(owner, owner.state).shown(ended)
	if err != nil || state.Sequence != "1" {
		t.Fatal(state, err)
	}
	// A command whose caller left while it ran is answered all the same.
	ctx, leave := context.WithCancel(t.Context())
	methods := over(t, New(leaver{owner, leave}, owner.state), hooks{})
	got, err := methods["computer.connector.start"].Handle(ctx, envelope.Request{
		OperationID: "operation",
		Body:        json.RawMessage(`{"kind":"start"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	answers(t, got, `{"status":"done",`+shownState+`}`)
}

// leaver is an owner whose caller leaves while it starts.
type leaver struct {
	*recorder
	leave func()
}

func (l leaver) Start(ctx context.Context, c connectioncap.StartCommand) connection.Outcome {
	l.leave()
	return l.recorder.Start(ctx, c)
}
