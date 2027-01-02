//go:build darwin || linux

package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// appName is the ChatGPT app the owner chose.
const appName = "Farol"

// confirmed is what the saved settings keep of ChatGPT's call.
func (e *engine) confirmed() *struct {
	TunnelId            any
	ConnectorGeneration any
	ConfirmedAt         any
} {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.fx.state, "config.json"))
	must(e.t, err)
	var held struct {
		Connectors struct {
			SecureMcp struct {
				Confirmed *struct {
					TunnelId            any
					ConnectorGeneration any
					ConfirmedAt         any
				}
			}
		}
	}
	must(e.t, json.Unmarshal(raw, &held))
	return held.Connectors.SecureMcp.Confirmed
}

// app saves the app the connector is used from.
func (e *engine) app(operation, generation string) {
	e.t.Helper()
	number, err := strconv.ParseUint(generation, 10, 64)
	must(e.t, err)
	e.change(operation, "selectApp", map[string]any{
		"name":                appName,
		"tunnelId":            saved.TunnelId,
		"connectorGeneration": number,
	})
}

// reads are the client's health and counters as the desktop hands them on.
func (e *engine) reads(binding wire.ComputerConnectorBinding) (wire.ComputerConnectorHealthRequest, wire.ComputerConnectorPollingRequest) {
	e.t.Helper()
	yes := true
	seen := e.observe(wire.ComputerTunnelObserve{
		Health:  &yes,
		Polling: &yes,
	})
	if seen.Health == nil || seen.Health.Snapshot == nil || seen.Polling == nil {
		e.t.Fatalf("the running client was not read: %+v", seen)
	}
	return wire.ComputerConnectorHealthRequest{
			Binding:            binding,
			ExpectedInstanceId: seen.Health.ExpectedInstanceId,
			Snapshot:           seen.Health.Snapshot,
		},
		wire.ComputerConnectorPollingRequest{
			Binding: binding,
			Samples: seen.Polling.Samples,
		}
}

// The desktop reads a connector that the engine opened, by the binding the
// window sees. After the owner's Stop and a new start the last binding gives
// nothing, and the same calls over the new one do. Only ChatGPT's call over the
// connector's own socket confirms the app.
func TestTheDesktopReadsOnlyTheConnectorThatRuns(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	first := e.connect()
	old := first.opened.Endpoint.Binding
	e.app("select-app", old.ConnectorGeneration)

	health, polling := e.reads(old)
	if seen := data[wire.ComputerConnectorHealthState](t, "ComputerConnectorHealthState",
		e.ok("computer.connector.health", health, "")); seen.State != "recent_transport" || !seen.LocalReady || seen.Binding != old {
		t.Fatalf("health: %+v", seen)
	}
	if seen := data[wire.ComputerConnectorPollingState](t, "ComputerConnectorPollingState",
		e.ok("computer.connector.polling", polling, "")); seen.State != "recent" || value(seen.Cycles) != "3" || value(seen.Errors) != "1" {
		t.Fatalf("polling: %+v", seen)
	}
	e.ok("computer.connector.verification", wire.ComputerConnectorVerificationQuery{Binding: old}, "")
	if held := e.confirmed(); held != nil {
		t.Fatalf("the desktop's own observation confirmed the app: %+v", held)
	}
	e.close(first, "stop")
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the start after the Stop:", got)
	}
	second := e.joins()
	binding := second.opened.Endpoint.Binding
	if binding == old {
		t.Fatalf("the next connector has the binding of the last: %+v", binding)
	}

	for method, body := range map[string]any{
		"health":       health,
		"polling":      polling,
		"verification": wire.ComputerConnectorVerificationQuery{Binding: old},
	} {
		if code := e.refused("computer.connector."+method, body, ""); code == "" {
			t.Errorf("%s of the last binding was refused without a code", method)
		}
	}
	// Even what the new client reports is refused under the last binding.
	health, polling = e.reads(old)
	e.refused("computer.connector.health", health, "")
	e.refused("computer.connector.polling", polling, "")

	health, polling = e.reads(binding)
	e.ok("computer.connector.health", health, "")
	e.ok("computer.connector.polling", polling, "")
	e.app("select-app-again", binding.ConnectorGeneration)
	// The app calls the status tool over the connector's own socket.
	second.ok("computer.connector.verification", wire.ComputerConnectorVerificationQuery{Binding: binding}, "")
	if held := e.confirmed(); held == nil || held.TunnelId != saved.TunnelId {
		t.Fatalf("the app was not confirmed: %+v", held)
	}
	e.close(second, "stop-again")
	e.stop(t)
}
