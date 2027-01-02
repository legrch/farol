package registry

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOpenReceivesTheSurvivingPagesCancelResultOnce(t *testing.T) {
	directory := private(t)
	first := serve(t, directory)
	first.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	first.admit()
	first.change("task.registry.observe", first.of(`{"taskId":"t","activity":"running"}`))
	first.ok("task.registry.cancel", first.of(`{"taskId":"t"}`), "TaskRegistryTicket", &wire.TaskRegistryTicket{})
	body := first.of(`{"cancellations":[{"taskId":"t","result":"cancelled"}]}`)
	first.stop()
	second := serve(t, directory)
	var state wire.TaskRegistryState
	second.ok("task.registry.open", body, "TaskRegistryState", &state)
	if state.Revision != "3" || state.Tasks[0].Lifecycle != "cancelled" {
		t.Fatal(state)
	}
	second.ok("task.registry.open", strings.Replace(body, "cancelled", "outcome_unknown", 1), "TaskRegistryState", &state)
	if state.Revision != "3" || state.Tasks[0].Lifecycle != "cancelled" {
		t.Fatal(state)
	}
}

func TestOpenAnswersTheWholeState(t *testing.T) {
	directory := private(t)
	first := serve(t, directory)
	var state wire.TaskRegistryState
	first.ok("task.registry.open", `{}`, "TaskRegistryState", &state)
	if state.Revision != "0" || state.Tasks == nil || len(state.Tasks) != 0 {
		t.Fatalf("%+v", state)
	}
	first.admit()
	first.change("task.registry.observe", first.of(`{"taskId":"t","activity":"running"}`))
	second := serve(t, directory)
	// One owner at a time.
	if out := second.send("task.registry.open", `{}`); out.Status != "unavailable" || out.Code != "TASK_STATE_UNAVAILABLE" {
		t.Fatal(out.Status, out.Code)
	}
	first.stop()
	second.ok("task.registry.open", `{}`, "TaskRegistryState", &state)
	if state.Revision != "3" || len(state.Tasks) != 1 || state.Tasks[0].Lifecycle != "outcome_unknown" {
		t.Fatalf("%+v", state)
	}
	second.ok("task.registry.open", `{}`, "TaskRegistryState", &state)
	if state.Revision != "3" {
		t.Fatal(state.Revision)
	}
}

func TestOpenOverAFileItCannotReadIsUnavailable(t *testing.T) {
	directory := private(t)
	if err := os.Mkdir(filepath.Join(directory, "live-tasks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "live-tasks", "live-tasks.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := serve(t, directory)
	if out := h.send("task.registry.open", `{}`); out.Status != "unavailable" || out.Code != "TASK_STATE_UNAVAILABLE" {
		t.Fatal(out.Status, out.Code)
	}
	h.refused("task.registry.read", `{}`, "TASK_STATE_UNAVAILABLE")
}

// Whatever file the service opens, its state has an answer in the closed shape,
// also where the file holds half of a surrogate pair.
func TestEveryStoredStateHasAWireAnswer(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../tests/fixtures/live-task-registry-corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name   string  `json:"name"`
			Text   *string `json:"text"`
			Base64 string  `json:"base64"`
			PadTo  int     `json:"padTo"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	answered := 0
	for _, c := range corpus.Cases {
		var input []byte
		if c.Text != nil {
			input = []byte(*c.Text)
		} else if input, err = base64.StdEncoding.DecodeString(c.Base64); err != nil {
			t.Fatal(err)
		}
		if c.PadTo != 0 {
			input = append([]byte(strings.Repeat(" ", c.PadTo-len(input))), input...)
		}
		directory := private(t)
		if err := os.Mkdir(filepath.Join(directory, "live-tasks"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "live-tasks", "live-tasks.json"), input, 0o600); err != nil {
			t.Fatal(err)
		}
		out := serve(t, directory).send("task.registry.open", `{}`)
		if out.Status == "ok" {
			answered++
			if err := wire.Validate("TaskRegistryState", out.Data); err != nil {
				t.Fatal(c.Name, err)
			}
		} else if out.Status != "unavailable" {
			t.Fatal(c.Name, out.Status, out.Code)
		}
	}
	if answered < 10 {
		t.Fatal(answered)
	}
}

// An earlier version's desktop told the engine after each open, one task at a
// time, that an Agent which owed a result had an unknown outcome. The open does
// it itself: the file and the answer hold what that record left, in one step.
func TestOpenLeavesOwingAgentsAsTheDesktopRecordedThem(t *testing.T) {
	directory, path := leftover(t)
	h := serve(t, directory)
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	binding := `"` + strings.Repeat("a", 64) + `"`
	answer := `{"revision":"8","tasks":[` +
		`{"taskId":"a","sessionId":"s-a","turnId":"u-a","label":"L a","hasComputer":false,"pinned":false,"lifecycle":"idle","agent":{"assignmentBindingSha256":` + binding + `,"phase":"outcome_unknown","workspaceId":"w-a","parentDelivery":"not_applicable","workspaceEnforcement":"not_applicable","resultAvailable":false}},` +
		`{"taskId":"b","sessionId":"s-b","turnId":"u-b","label":"L b","hasComputer":false,"pinned":false,"lifecycle":"completed","agent":{"phase":"outcome_unknown","workspaceId":"w-b","parentDelivery":"not_applicable","workspaceEnforcement":"not_applicable","resultAvailable":false}},` +
		`{"taskId":"c","sessionId":"s-c","turnId":"u-c","label":"L c","hasComputer":false,"pinned":false,"lifecycle":"outcome_unknown","agent":{"phase":"outcome_unknown","workspaceId":"w-c","parentDelivery":"not_applicable","workspaceEnforcement":"not_applicable","resultAvailable":false}},` +
		`{"taskId":"d","sessionId":"s-d","turnId":"u-d","label":"L d","hasComputer":false,"pinned":false,"lifecycle":"idle","agent":{"phase":"completed","workspaceId":"w-d","parentDelivery":"acknowledged","workspaceEnforcement":"verified","resultAvailable":true,"observation":"current"}}]}`
	if out := h.send("task.registry.read", `{}`); string(out.Data) != answer {
		t.Fatalf("%s", out.Data)
	}
	record := func(id, lifecycle, agent string) string {
		return `    {
      "taskId": "` + id + `",
      "sessionId": "s-` + id + `",
      "turnId": "u-` + id + `",
      "label": "L ` + id + `",
      "provider": "chatgpt",
      "requestedModel": null,
      "observedModel": null,
      "requestedMode": null,
      "observedMode": null,
      "hasComputer": false,
      "pinned": false,
      "lifecycle": "` + lifecycle + `",
      "agent": {
` + agent + `
      },
      "conversationUrl": null
    }`
	}
	unknown := func(workspace string) string {
		return `        "phase": "outcome_unknown",
        "workspaceId": "` + workspace + `",
        "parentDelivery": "not_applicable",
        "workspaceEnforcement": "not_applicable",
        "resultAvailable": false`
	}
	stored := "{\n  \"schema\": 1,\n  \"revision\": 8,\n  \"tasks\": [\n" + strings.Join([]string{
		record("a", "idle", "        \"assignmentBindingSha256\": "+binding+",\n"+unknown("w-a")),
		record("b", "completed", unknown("w-b")),
		record("c", "outcome_unknown", unknown("w-c")),
		record("d", "idle", `        "phase": "completed",
        "workspaceId": "w-d",
        "parentDelivery": "acknowledged",
        "workspaceEnforcement": "verified",
        "resultAvailable": true,
        "observation": "current"`),
	}, ",\n") + "\n  ],\n  \"updatedAt\": "
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), stored) {
		t.Fatal(err, string(data))
	}
}

// Directly after the open, a task whose Agent owed a result is judged by its own
// lifecycle alone.
func TestATaskOfASettledAgentObeysItsLifecycleAlone(t *testing.T) {
	directory, _ := leftover(t)
	h := serve(t, directory)
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	ref := func(id, more string) string { return `{"taskId":"` + id + `","turnId":"u-` + id + `"` + more + `}` }
	for command, facts := range map[string]string{
		"close":  "",
		"cancel": `,"route":true`,
		"rename": "",
	} {
		var plan wire.TaskRegistrySteps
		h.ok("task.registry.steps", `{"command":"`+command+`","task":"a","writable":true`+facts+`}`, "TaskRegistrySteps", &plan)
		want := map[string][]string{
			"close":  {"remove", "context", "route"},
			"cancel": {"page"},
			"rename": {},
		}[command]
		if !slices.Equal(plan.Steps, want) {
			t.Fatal(command, plan.Steps)
		}
	}
	if got := h.change("task.registry.edit", ref("a", `,"label":"Renamed"`)).Task; got.Label != "Renamed" {
		t.Fatalf("%+v", got)
	}
	// Nothing runs in the task, so there is nothing to cancel; once its chat
	// runs, the Cancel is the page's.
	h.refused("task.registry.cancel", ref("a", ""), "TASK_NOT_RUNNING")
	h.change("task.registry.observe", ref("a", `,"activity":"running"`))
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", ref("a", ""), "TaskRegistryTicket", &ticket)
	h.change("task.registry.cancelled", `{"ticket":"`+ticket.Ticket+`","result":"cancelled"}`)
	for _, id := range []string{"a", "b", "c"} {
		if got := h.change("task.registry.close", ref(id, "")).Task; got != nil {
			t.Fatalf("%+v", got)
		}
	}
}

// leftover is a state directory with the file an earlier version left: Agents
// that run or were never taken, one of them on a running turn, and one whose
// result was taken.
func leftover(t *testing.T) (directory, path string) {
	t.Helper()
	task := func(id, lifecycle, agent string) string {
		return `{"taskId":"` + id + `","sessionId":"s-` + id + `","turnId":"u-` + id + `","label":"L ` + id +
			`","provider":"chatgpt","requestedModel":null,"observedModel":null,"requestedMode":null,"observedMode":null,` +
			`"hasComputer":false,"pinned":false,"lifecycle":"` + lifecycle + `","agent":{` + agent + `},"conversationUrl":null}`
	}
	file := `{"schema":1,"revision":7,"updatedAt":"2026-12-01T00:00:00.000Z","tasks":[` + strings.Join([]string{
		task("a", "idle", `"assignmentBindingSha256":"`+strings.Repeat("a", 64)+`","phase":"running","workspaceId":"w-a","parentDelivery":"not_applicable","workspaceEnforcement":"verified","resultAvailable":false,"observation":"current"`),
		task("b", "completed", `"phase":"completed","workspaceId":"w-b","parentDelivery":"pending","workspaceEnforcement":"verified","resultAvailable":true,"observation":"unavailable"`),
		task("c", "running", `"phase":"completed","workspaceId":"w-c","parentDelivery":"not_applicable","workspaceEnforcement":"not_applicable","resultAvailable":true`),
		task("d", "idle", `"phase":"completed","workspaceId":"w-d","parentDelivery":"acknowledged","workspaceEnforcement":"verified","resultAvailable":true,"observation":"current"`),
	}, ",") + `]}`
	directory = private(t)
	path = filepath.Join(directory, "live-tasks", "live-tasks.json")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory, path
}
