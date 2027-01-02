package admission

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The fixture is every command of the desktop's schema with what its admission
// answers in every state, recorded from TypeScript before Go decided it, and
// frozen.
func TestCommandsReplayDesktopRows(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/authority-change-kinds.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name    string
			Changes bool
			Drained bool
			// One answer per state: an Agent, the connector and the drain,
			// counted as bits 4, 2 and 1. No desktop has a working Agent, so
			// the states with that bit are not replayed.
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
		for state, want := range row.Refusals[:4] {
			facts := Facts{
				ConnectorRunning: state&2 != 0,
				Drainable:        state&1 != 0,
			}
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
		unconfirmed bool
		running     bool
		want        Route
	}{
		{true, true, Unconfirmed}, {true, false, Unconfirmed}, {false, true, Drain}, {false, false, Stopped},
	} {
		if got := Select(c.unconfirmed, c.running); got != c.want {
			t.Fatal(c.unconfirmed, c.running, got)
		}
	}
}

// A change that is applied for a command is one the command stands for, and a
// command that changes nothing or is made by another owner stands for none.
func TestAChangeIsAppliedForItsOwnCommandAlone(t *testing.T) {
	seen := map[string]Command{}
	for command, kinds := range applied {
		if rule, known := Of(command); !known || !rule.Changes() {
			t.Fatal(command, "changes nothing")
		}
		for _, kind := range kinds {
			if !Applies(command, kind) || !Applied(kind) {
				t.Fatal(command, kind)
			}
			seen[kind] = command
		}
	}
	for command, kind := range map[Command]string{
		"computer.rename":           "remove",
		"computer.remove-workspace": "rename",
		"computer.update-access":    "policy",
		AddFolder:                   "add",
		VerifyFolder:                "verify",
		"connector.start":           "selectTunnel",
		"":                          "",
	} {
		if Applies(command, kind) {
			t.Fatal(command, "stands for", kind)
		}
	}
	for _, kind := range []string{"selectTunnel", "attach", "general", "observeRuntime"} {
		if by, applies := seen[kind]; applies || Applied(kind) {
			t.Fatal(kind, "is applied for", by)
		}
	}
}

func TestCommandWithdrawalUsesCurrentChoice(t *testing.T) {
	for _, tc := range []struct {
		before string
		after  string
		want   bool
	}{
		{"full", "workspace", true}, {"full", "verification", true}, {"full", "none", true}, {"workspace", "full", false}, {"none", "workspace", false}, {"", "workspace", false}, {"", "none", true},
	} {
		if WithdrawsCommands(tc.after, tc.before) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestReductionRouteRequiresAnExplicitWithdrawal(t *testing.T) {
	for _, row := range []struct {
		kind    Command
		key     string
		value   any
		ceiling bool
		want    bool
	}{
		{"computer.update-access", "access", "read", false, true},
		{"computer.update-access", "access", "write", false, false},
		{"computer.update-commands", "commands", "none", false, true},
		{"computer.update-commands", "commands", "workspace", true, true},
		{"computer.update-commands", "commands", "workspace", false, false},
		{"computer.update-git-history", "approved", false, false, true},
		{"computer.update-git-history", "approved", true, false, false},
		{"computer.update-git-history", "approved", nil, false, false},
		{"host.remove-codex", "kind", "host.remove-codex", false, true},
	} {
		command := document.New(document.Pair{
			Key:   row.key,
			Value: row.value,
		})
		if Reduces(row.kind, command, row.ceiling) != row.want {
			t.Fatal(row)
		}
	}
}
