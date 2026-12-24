//go:build darwin || linux

package engine

import (
	"encoding/json"
	"strconv"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The core opens a bounded number of connector sessions in ten minutes, and the
// owner reaches it with Stop and Start alone. The next one is refused with
// nothing stopped, started or left unknown.
func TestTheLimitOfStartsRefusesAndLeavesNothingUnknown(t *testing.T) {
	t.Parallel()
	const opens = 32
	fx, e, _ := serving(t)
	stop := func(n int) {
		t.Helper()
		stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
			e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop-"+strconv.Itoa(n)))
		if stopped.Status != "done" {
			t.Fatalf("stop %d: %s %s", n, stopped.Status, value(stopped.Code))
		}
	}
	// The connect was the first.
	for n := 2; n <= opens; n++ {
		stop(n)
		if got := e.starts("start", "start-"+strconv.Itoa(n)); got != "done" {
			t.Fatalf("start %d: %s", n, got)
		}
	}
	const limited = "refused CONNECTOR_START_LIMIT"
	// A repair would stop what runs before it opens: it is refused first.
	if got := e.starts("repair", "repair-beyond"); got != limited || !e.connection().Running {
		t.Fatalf("a repair beyond the limit: %s, running %v", got, e.connection().Running)
	}
	stop(0)
	ran := len(fx.runs(t))
	for _, operation := range []string{"beyond", "beyond-again"} {
		if got := e.starts("start", operation); got != limited {
			t.Fatal("a start beyond the limit:", got)
		}
	}
	_, raw := e.publish("publish-limited")
	var saved struct {
		Connectors struct {
			SecureMcp struct {
				Runtime json.RawMessage `json:"runtime"`
			} `json:"secureMcp"`
		} `json:"connectors"`
	}
	must(t, json.Unmarshal(raw, &saved))
	if string(saved.Connectors.SecureMcp.Runtime) != "null" || len(fx.runs(t)) != ran || e.connection().Unresolved {
		t.Fatalf("the refused starts left %s, ran %d of %d", saved.Connectors.SecureMcp.Runtime, len(fx.runs(t)), ran)
	}
	e.end(t)
}
