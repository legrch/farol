package admission

import (
	"encoding/json"
	"os"
	"testing"
)

// The fixture is every command of the desktop's schema with what its admission
// answers in every state, recorded from TypeScript by
// tests/integration/authority-change-cases.test.ts.
func TestCommandsReplayDesktopRows(t *testing.T) {
	raw, err := os.ReadFile("../../../../tests/fixtures/authority-change-kinds.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name             string
			Changes, Drained bool
			// One answer per state: the Agent, the connector and the drain,
			// counted as bits 4, 2 and 1.
			Refusals []string
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	seen := map[Command]bool{}
	for _, row := range table.Cases {
		rule, known := Of(Command(row.Name))
		if !known {
			t.Fatal("the desktop has a command there is no rule for", row.Name)
		}
		seen[Command(row.Name)] = true
		if rule.Changes() != row.Changes || rule.Drained != row.Drained {
			t.Fatalf("%s is %+v, the desktop changes=%v drained=%v", row.Name, rule, row.Changes, row.Drained)
		}
		if len(row.Refusals) != 8 {
			t.Fatal(row.Name, "has not every state")
		}
		for state, want := range row.Refusals {
			facts := Facts{AgentActive: state&4 != 0, ConnectorRunning: state&2 != 0, Drainable: state&1 != 0}
			if got := rule.Refusal(facts); got != want {
				t.Fatalf("%s over %+v: %q, the desktop %q", row.Name, facts, got, want)
			}
		}
	}
	if len(seen) != len(rules) {
		t.Fatal("rules for commands the desktop does not have", len(rules), len(seen))
	}
}

func TestRouteReplaysDesktopOrder(t *testing.T) {
	for _, c := range []struct {
		unconfirmed, running bool
		want                 Route
	}{
		{true, true, Unconfirmed}, {true, false, Unconfirmed}, {false, true, Drain}, {false, false, Stopped},
	} {
		if got := Select(c.unconfirmed, c.running); got != c.want {
			t.Fatal(c.unconfirmed, c.running, got)
		}
	}
}
