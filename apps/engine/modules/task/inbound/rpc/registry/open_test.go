package registry

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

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
