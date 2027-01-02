package connection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/envelope"
)

const connectMethod = "computer.connector.connect"

// An invented value in the shape of a key: no account accepts it.
const marker = "fixture-runtime-key-marker-0000000000"

func TestConnectCarriesStopSettlement(t *testing.T) {
	owner := &recorder{
		outcome: connection.Outcome{
			Status:      connectioncap.Unknown,
			Code:        "CONNECTOR_START_FAILED",
			StopSettles: true,
		},
		step: "saved-connection",
	}
	answers(t, call(t, served(t, owner), "computer.connector.connect", "pending", `{"tunnelId":"t","revision":"1","computerId":"desktop"}`),
		`{"status":"unknown","code":"CONNECTOR_START_FAILED","step":"saved-connection",`+shownState+`,"stopSettles":true,"credentials":"not-started","connection":"unknown","recoveryDisposition":"kept"}`)
}

func TestConnectRequiresRevisionAndComputerID(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for _, body := range []string{
		`{"tunnelId":"t","revision":"1"}`,
		`{"tunnelId":"t","computerId":"desktop"}`,
	} {
		if got := call(t, methods, connectMethod, "missing", body); got.Status != "refused" || len(owner.calls) != 0 {
			t.Fatal(got)
		}
	}
}

func TestAConnectAnswersTheStepItReached(t *testing.T) {
	owner := &recorder{step: "saved-complete"}
	methods := served(t, owner)
	answers(t, call(t, methods, connectMethod, "bare", `{"tunnelId":"t","revision":"1","computerId":"desktop"}`), `{"status":"done","step":"saved-complete",`+shownState+`,"credentials":"not-started","connection":"connected","recoveryDisposition":"kept"}`)
	tunnel := "tunnel"
	owner.outcome, owner.step = made(), "credentials"
	owner.connect.Recovery = &connector.KeyRecovery{
		Generation: 1,
		Revision:   18446744073709551615,
		TunnelID:   &tunnel,
	}
	answers(t, call(t, methods, connectMethod, "full", `{"tunnelId":"t","revision":"1","computerId":"desktop","key":"`+marker+`"}`),
		`{"status":"unknown","code":"CODE","step":"credentials","retryAtMillis":"1900000600000",`+shownState+
			`,"recovery":{"generation":"1","revision":"18446744073709551615","tunnelId":"tunnel"},`+madeAttempt+`,`+madeEvidence+`,"credentials":"unknown","connection":"not-started","recoveryDisposition":"held"}`)
	owner.outcome, owner.step = connection.Outcome{Status: connectioncap.Refused}, "credential-admission"
	owner.connect.Recovery = nil
	answers(t, call(t, methods, connectMethod, "unnamed", `{"tunnelId":"t","revision":"1","computerId":"desktop"}`),
		`{"status":"refused","step":"credential-admission",`+shownState+`,"credentials":"not-started","connection":"not-started","recoveryDisposition":"kept"}`)
}

func TestAConnectReachesItsOwnerWhole(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	call(t, methods, connectMethod, "bare", `{"tunnelId":"t","revision":"1","computerId":"desktop"}`)
	call(t, methods, connectMethod, "empty", `{"tunnelId":"t","revision":"1","computerId":"desktop","key":""}`)
	call(t, methods, connectMethod, "full", `{"tunnelId":"t","revision":"1","computerId":"desktop","key":"`+marker+`","recovery":{"generation":"1","revision":"2","tunnelId":"old"}}`)
	bare, _ := owner.calls[0].(connectioncap.ConnectCommand)
	empty, _ := owner.calls[1].(connectioncap.ConnectCommand)
	full, _ := owner.calls[2].(connectioncap.ConnectCommand)
	if bare.Revision != 1 || bare.ComputerID != "desktop" || bare.TunnelID != "t" || bare.Key != nil || bare.Recovery != nil {
		t.Fatal("bare")
	}
	// An empty key that is there is still a key given.
	if empty.Key == nil || empty.Key.Reveal() != "" {
		t.Fatal("empty")
	}
	if full.Key == nil || full.Key.Reveal() != marker || full.Recovery == nil || full.Recovery.Generation != 1 ||
		full.Recovery.Revision != 2 || full.Recovery.TunnelID == nil || *full.Recovery.TunnelID != "old" {
		t.Fatal("full")
	}
}

// The key leaves the message before its owner is asked, not only after.
func TestTheMessageGivesUpItsKey(t *testing.T) {
	for _, fails := range []error{nil, errors.New("lost")} {
		key := marker
		in := &computerv1.ConnectorConnect{
			TunnelId:   "t",
			Revision:   1,
			ComputerId: "desktop",
			Key:        &key,
		}
		owner := &recorder{lost: fails}
		held := true
		owner.asked = func() { held = in.Key != nil }
		_, err := New(owner, owner.state).Connect(t.Context(), in)
		if !errors.Is(err, fails) || held || in.Key != nil {
			t.Fatal("the message holds the key", err)
		}
		if asked, _ := owner.calls[0].(connectioncap.ConnectCommand); asked.Key == nil || asked.Key.Reveal() != marker {
			t.Fatal("the owner did not get the key")
		}
	}
}

// No answer, refusal or failure carries the key.
func TestNoOutcomeCarriesTheKey(t *testing.T) {
	body := `{"tunnelId":"t","revision":"1","computerId":"desktop","key":"` + marker + `"}`
	lost := errors.New("lost")
	ctx, leave := context.WithCancel(t.Context())
	leave()
	for name, row := range map[string]struct {
		owner     recorder
		ctx       context.Context
		operation string
		bodies    []string
	}{
		"owner":    {recorder{fails: lost}, t.Context(), "operation", []string{body}},
		"state":    {recorder{lost: lost}, t.Context(), "operation", []string{body}},
		"left":     {recorder{}, ctx, "operation", []string{body}},
		"repeated": {recorder{}, t.Context(), "operation", []string{body, body}},
		"unnamed":  {recorder{}, t.Context(), "", []string{body}},
		"invalid": {recorder{}, t.Context(), "operation", []string{`{"key":"` + marker + `"}`,
			`{"tunnelId":"t","revision":"1","computerId":"desktop","key":"` + marker + `","more":1}`, `{"key":"` + marker}},
	} {
		methods := served(t, &row.owner)
		for _, body := range row.bodies {
			out, err := methods[connectMethod].Handle(row.ctx, envelope.Request{
				OperationID: row.operation,
				Body:        json.RawMessage(body),
			})
			said, _ := json.Marshal(out)
			if strings.Contains(string(said), marker) || out != nil && strings.Contains(string(out.Data), marker) ||
				err != nil && strings.Contains(err.Error(), marker) {
				t.Fatal(name, "carries the key")
			}
		}
	}
}

func TestConnectAndObserveCarryEveryPublishedStep(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for _, step := range []connection.Step{
		"discovery", "stop", "credential-admission", "credentials", "connection-admission", "connection",
		"saved-connection", "repair", "saved-health", "health", "complete",
	} {
		owner.step = step
		owner.watched.Step = step
		owner.watched.Sequence++
		input := `{"tunnelId":"t","revision":"1","computerId":"desktop"}`
		switch step {
		case "credentials", "connection-admission", "connection", "health", "complete":
			input = `{"tunnelId":"t","revision":"1","computerId":"desktop","key":"` + marker + `"}`
		}
		made := call(t, methods, connectMethod, string(step), input)
		seen := call(t, methods, observation, "", `{"after":"0","deadlineMillis":"`+soon()+`"}`)
		if made.Status != "ok" || seen.Status != "ok" {
			t.Fatal(step, made.Status, seen.Status)
		}
	}
}
