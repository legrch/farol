package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
)

// The table was written by the TypeScript that decided these refusals. A row is
// a command, what differs from the case that allows everything, and the answer.
const (
	orderTable = "../../../../../../tests/fixtures/task-command-order.txt"
	// The plans the desktop takes, which its own test holds against this file.
	planTable = "../../../../../../tests/fixtures/task-command-plans.json"
)

const orderTask = "task-1"

// orderRow reads one row's left side.
func orderRow(t *testing.T, left string) (Registry, Command) {
	t.Helper()
	words := strings.Fields(left)
	facts := map[string]string{}
	for _, word := range words[1:] {
		name, value, _ := strings.Cut(word, "=")
		facts[name] = value
	}
	flag := func(name, allowed string) bool {
		if value, set := facts[name]; set {
			return value == "1"
		}
		return allowed == "1"
	}
	command := Command{
		Verb: Verb(words[0]), Task: orderTask, Closed: flag("closed", "0"), Demo: flag("demo", "0"),
		Pending: flag("pending", "0"), Writable: flag("writable", "1"), Busy: flag("busy", "0"),
		Ready: flag("ready", "1"), Page: flag("page", "1"), Route: flag("route", "1"),
		Closing: flag("closing", "0"), Surface: flag("surface", "0"), Turn: TurnNone,
	}
	if turn, set := facts["turn"]; set {
		command.Turn = Turning(turn)
	}
	task := facts["task"]
	held := task != "none"
	if command.Verb == ThreadTurn {
		if !flag("identity", "1") {
			command.Task = strings.Repeat("x", 121)
		}
		held = flag("live", "0") && flag("identity", "1")
	}
	registry := Registry{}
	if held {
		agent := map[string]AgentSummary{
			"running":     {Presence: Reported, Phase: AgentRunning},
			"undelivered": {Presence: Reported, Phase: AgentCompleted, Delivery: DeliveryNone},
			"delivered":   {Presence: Reported, Phase: AgentCompleted, Delivery: DeliveryAcknowledged},
			"unresolved":  {Presence: Reported, Phase: AgentUnknown},
		}[task]
		registry.entries = []entry{{task: Task{ID: orderTask, Agent: agent}}}
	}
	return registry, command
}

// orderAnswer spells an answer as the desktop's own tests do.
func orderAnswer(command Command, steps []Step, err error) string {
	if err != nil {
		return err.Error()
	}
	var named []string
	for _, step := range steps {
		named = append(named, string(step))
	}
	all := strings.Join(named, ",")
	switch {
	case command.Verb == ThreadTurn && all == "input,context,open":
		return "clean"
	case command.Verb == CloseTask && all == "remove,input,context,route":
		return "close"
	case command.Verb == AgentTask && all == "":
		return "pass"
	case all == "":
		return string(command.Verb)
	}
	return all
}

func TestStepsAnswersEveryRowOfTheFrozenOrder(t *testing.T) {
	data, err := os.ReadFile(orderTable)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(rows) < 300 {
		t.Fatalf("rows = %d", len(rows))
	}
	for _, row := range rows {
		left, want, found := strings.Cut(row, " => ")
		if !found {
			t.Fatalf("row %q", row)
		}
		registry, command := orderRow(t, left)
		steps, err := registry.Steps(command)
		if got := orderAnswer(command, steps, err); got != want {
			t.Errorf("%q = %q, want %q", left, got, want)
		}
	}
}

func TestStepsGivesExactlyThePlansTheDesktopTakes(t *testing.T) {
	data, err := os.ReadFile(planTable)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][][]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	rows, err := os.ReadFile(orderTable)
	if err != nil {
		t.Fatal(err)
	}
	given := map[string]map[string]bool{}
	for _, row := range strings.Split(strings.TrimSpace(string(rows)), "\n") {
		left, _, _ := strings.Cut(row, " => ")
		registry, command := orderRow(t, left)
		if steps, err := registry.Steps(command); err == nil {
			if given[string(command.Verb)] == nil {
				given[string(command.Verb)] = map[string]bool{}
			}
			given[string(command.Verb)][fmt.Sprint(steps)] = true
		}
	}
	taken := map[string]map[string]bool{}
	for verb, plans := range want {
		taken[verb] = map[string]bool{}
		for _, plan := range plans {
			taken[verb][fmt.Sprint(plan)] = true
		}
	}
	if !maps.EqualFunc(given, taken, maps.Equal) {
		t.Errorf("Go gives %v, the desktop takes %v", given, taken)
	}
}

func TestStepsCountsAThreadIdentityAsTheDesktopDoes(t *testing.T) {
	command := Command{Verb: ThreadTurn, Writable: true, Ready: true}
	for _, test := range []struct {
		task string
		err  error
	}{
		{"", ErrIdentity},
		{strings.Repeat("x", 120), nil},
		{strings.Repeat("x", 121), ErrIdentity},
		// One character outside the basic plane counts as two.
		{strings.Repeat("\U0001F600", 60), nil},
		{strings.Repeat("\U0001F600", 60) + "x", ErrIdentity},
	} {
		command.Task = test.task
		if _, err := (Registry{}).Steps(command); !errors.Is(err, test.err) {
			t.Errorf("%d bytes: %v, want %v", len(test.task), err, test.err)
		}
	}
}

func TestStepsRefusesAnUnknownVerbAndChangesNothing(t *testing.T) {
	registry, _ := orderRow(t, "rename")
	before := registry.Revision()
	if _, err := registry.Steps(Command{Verb: "other", Writable: true}); !errors.Is(err, ErrValue) {
		t.Fatal(err)
	}
	if _, err := registry.Steps(Command{Verb: CloseTask, Task: orderTask, Writable: true}); err != nil {
		t.Fatal(err)
	}
	if _, found := registry.Task(orderTask); !found || registry.Revision() != before {
		t.Fatal("a judgement changed the tasks")
	}
}
