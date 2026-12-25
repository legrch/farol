package connection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestNoCommandRunsWithoutItsShapeAndAFreshOperation(t *testing.T) {
	claims := 0
	calls := Calls{Claim: func(id string) error {
		claims++
		if id == "used" {
			return fence.ErrReused
		}
		return errors.New("no more")
	}}
	ctx := context.Background()
	bodies := map[string]string{
		"computer.connector.start": `{"kind":"start"}`, "computer.connector.stop": `{"kind":"owner"}`,
		"computer.connector.connect": `{"tunnelId":"t"}`, "computer.connector.signal": `{"kind":"wake"}`,
		"computer.resume.signal": `{"kind":"answered"}`,
	}
	methods := calls.Methods()
	if len(methods) != len(bodies)+1 {
		t.Fatal(len(methods))
	}
	for name, body := range bodies {
		if !methods[name].Concurrent {
			t.Fatal(name, "holds the lane")
		}
		// One method tells the owner that the desktop is gone.
		if (methods[name].PeerGone != nil) != (name == "computer.connector.start") {
			t.Fatal(name, "and the end of the pipe")
		}
		// There is no owner behind these calls: one that ran would end the test.
		for _, row := range []struct{ operation, body, status, code string }{
			{"used", body, "unknown", codeRepeated}, {"fresh", body, "refused", ""}, {"", body, "refused", ""},
			{"used", `{"kind":"other"}`, "refused", ""}, {"used", `{}`, "refused", ""},
		} {
			got, err := methods[name].Handle(ctx, envelope.Request{OperationID: row.operation, Body: json.RawMessage(row.body)})
			if err != nil || got.Status != row.status || row.code != "" && got.Code != row.code {
				t.Fatal(name, row, got, err)
			}
		}
	}
	if claims != 2*len(bodies) {
		t.Fatal(claims)
	}
	for _, body := range []string{`{"after":"0","deadlineMillis":"1"}`, `{"after":"0"}`} {
		if got, err := methods["computer.connector.observe"].Handle(ctx, envelope.Request{Body: json.RawMessage(body)}); err != nil || got.Status == "ok" {
			t.Fatal(body, got, err)
		}
	}
}

// Only a start and the Stop that a page asks can be the folder flow's.
func TestNoOtherKindIsTheFolderFlows(t *testing.T) {
	methods := Calls{Claim: func(string) error { return nil }}.Methods()
	for name, kinds := range map[string][]string{"computer.connector.start": {"repair"},
		"computer.connector.stop": {"quit", "update", "renewed"}} {
		for _, kind := range kinds {
			got, err := methods[name].Handle(context.Background(), envelope.Request{OperationID: "fresh",
				Body: json.RawMessage(`{"kind":"` + kind + `","resume":true}`)})
			if err != nil || got.Status != "refused" {
				t.Fatal(name, kind, got, err)
			}
		}
	}
}

func TestASessionIsShownWithItsBindingAndNothingMore(t *testing.T) {
	bound := connector.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "3"}
	const named = `"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"3"}`
	for want, held := range map[string]connector.Session{
		`null`:                        {},
		`{` + named + `,"open":true}`: {Binding: bound, Open: true},
		`{` + named + `,"open":false,"ended":"lost"}`: {Binding: bound, Ended: connector.EndedByLoss},
	} {
		raw, err := json.Marshal(session(held))
		if err != nil || string(raw) != want {
			t.Fatal(string(raw), err)
		}
	}
}

func TestAnAnswerCarriesItsAttemptAndEvidence(t *testing.T) {
	calls := Calls{State: func(ctx context.Context) (wire.SettingsDocumentState, error) {
		return wire.SettingsDocumentState{Sequence: "1", Served: "none"}, ctx.Err()
	}}
	ended, end := context.WithCancel(context.Background())
	end()
	// A request that ended does not take the answer away.
	if state, err := calls.shown(ended); err != nil || state.Sequence != "1" {
		t.Fatal(state, err)
	}
	if attempt(nil) != nil || evidence(nil) != nil {
		t.Fatal("made up")
	}
	id := strings.Repeat("a", 32)
	outcome, err := envelope.ShapedResult("ComputerConnectorStarted", wire.ComputerConnectorStarted{Status: statuses[app.Unknown], State: wire.SettingsDocumentState{Sequence: "1", Served: "none"},
		Attempt:  attempt(&capability.ConnectionAttempt{RequestID: id, OperationID: id, Unknown: true}),
		Evidence: evidence(&capability.ConnectionEvidence{RuntimeGeneration: id, ComputerGeneration: 3, BuildID: id})}, nil)
	if err != nil || !strings.Contains(string(outcome.Data), `"computerGeneration":"3"`) || !strings.Contains(string(outcome.Data), `"unknown":true`) {
		t.Fatal(outcome, err)
	}
	// The time of the next start crosses as milliseconds, absent where none is.
	if at := millis(time.UnixMilli(1900000600000)); at == nil || *at != "1900000600000" || millis(time.Time{}) != nil {
		t.Fatal(at)
	}
}
