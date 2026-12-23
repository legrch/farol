//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// saved is the tunnel and its key as the owner types them.
var saved = wire.ComputerConnectorConnect{TunnelId: "tunnel_" + strings.Repeat("a", 32), Key: &key}

// push says what the desktop knows, which opens admission: no Quit, no Agent, a
// kept fence, and where the app has what the client runs.
func (e *engine) push(client tunnel, counter int, quit bool) {
	e.t.Helper()
	held := true
	applied := data[wire.ComputerDesktopFactsResponse](e.t, "ComputerDesktopFactsResponse",
		e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: strconv.Itoa(counter), Quit: quit,
			Fresh: e.fresh, Fence: &wire.ComputerDesktopFence{Status: "kept", Held: &held},
			Resources: &wire.ComputerDesktopResources{Executable: client.executable.Path, Directory: filepath.Join(e.fx.root, "tmp"),
				Home: &client.host.Home, Temp: &client.host.Temp, Client: &client.executable}}, "push-"+strconv.Itoa(counter)))
	if !applied.Applied {
		e.t.Fatal("the facts were not taken")
	}
}

func deadline() string {
	return strconv.FormatInt(time.Now().Add(5*time.Second).UnixMilli(), 10)
}

// connection is what the window sees of the connector now.
func (e *engine) connection() wire.ComputerConnectorObserved {
	e.t.Helper()
	return data[wire.ComputerConnectorObserved](e.t, "ComputerConnectorObserved",
		e.ok("computer.connector.observe", wire.ComputerConnectorObserve{After: "0", DeadlineMillis: deadline()}, ""))
}

// choose saves the client, as the desktop does once it probed one.
func (e *engine) choose(client tunnel) {
	e.t.Helper()
	e.change("choose-client", "selectClient", map[string]any{"executablePath": client.executable.Path,
		"executableSha256": client.executable.Sha256, "version": "1.0.0", "protocol": "openai-tunnel-client/v1"})
}

// connects saves the key and starts the connector as the owner's button does.
func (e *engine) connects(operation string) {
	e.t.Helper()
	made := data[wire.ComputerConnectorConnected](e.t, "ComputerConnectorConnected", e.ok("computer.connector.connect", saved, operation))
	if made.Status != "done" || made.Step != "complete" || made.Evidence == nil {
		e.t.Fatalf("connect: %s at %s: %s %+v", made.Status, made.Step, value(made.Code), made.Attempt)
	}
}

// starts asks one start or repair.
func (e *engine) starts(kind, operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStarted](e.t, "ComputerConnectorStarted",
		e.ok("computer.connector.start", wire.ComputerConnectorStart{Kind: kind}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// runs are the addresses of the clients that ran, in their order.
func (fx *fixture) runs(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	var addresses []string
	for line := range strings.Lines(string(raw)) {
		if address, listens := strings.CutPrefix(strings.TrimSpace(line), "listens "); listens {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

// The owner's button saves the key and starts the client, once: a repeated
// request runs nothing. The owner's Stop ends it, and a start brings it back.
func TestTheOwnersConnectionStartsStopsAndStartsAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	if got := e.starts("start", "early"); got != "refused AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a start before the desktop said anything:", got)
	}
	e.push(client, 1, false)
	e.choose(client)
	e.connects("connect")
	if seen := e.connection(); !seen.Running || seen.Unresolved || seen.Busy || seen.Reserved || seen.RuntimeGeneration == nil {
		t.Fatalf("after the start: %+v", seen)
	}
	if again := e.call("computer.connector.connect", saved, "connect"); again.Status != "unknown" {
		t.Fatalf("a repeated request: %s %s", again.Status, value(again.Code))
	}
	if got := e.starts("start", "beside"); got != "refused CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("a start beside a running client:", got)
	}
	if ran := fx.runs(t); len(ran) != 1 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("stop: %s %s", stopped.Status, value(stopped.Code))
	}
	gone(t, fx.runs(t)[0])
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the start after the Stop:", got)
	}
	if ran := fx.runs(t); len(ran) != 2 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	e.end(t)
	gone(t, fx.runs(t)[1])
}
