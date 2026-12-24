package policy

import (
	"errors"
	"reflect"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// widen spells the facts of a connector row as the adapter reads them.
func widen(row map[string]any) map[string]any {
	computer := row["computer"].(map[string]any)
	return map[string]any{
		"revision":  row["revision"],
		"computer":  map[string]any{"generation": computer["generation"], "workspaces": computer["workspaces"]},
		"step":      map[string]any{"verified": computer["verified"]},
		"connector": row["connector"], "connect": row["connect"],
	}
}

// The desktop rows through the adapter's own decoding and spelling. The rows
// where Go answers otherwise on purpose are replayed by the domain.
func TestConnectorRowsThroughTheAdapter(t *testing.T) {
	var table struct {
		Cases []struct {
			Name     string         `json:"name"`
			Op       string         `json:"op"`
			Settings map[string]any `json:"settings"`
			Input    map[string]any `json:"input"`
			Answer   map[string]any `json:"answer"`
			Differs  string         `json:"difference"`
		} `json:"cases"`
	}
	read(t, "connector-record-cases.json", &table)
	ran := map[string]bool{}
	for _, row := range table.Cases {
		// Invalidation is a step of apply, not a rule of its own.
		if row.Differs != "" || row.Op == "invalidate" {
			continue
		}
		ran[row.Op] = true
		for _, name := range []string{"next", "after"} {
			if written, ok := row.Input[name].(map[string]any); ok {
				row.Input[name] = widen(written)
			}
		}
		delta, err := apply(t, widen(row.Settings), row.Op, row.Input)
		answer := any(map[string]any{"delta": delta})
		var refusal connector.Refusal
		if errors.As(err, &refusal) {
			answer = map[string]any{"refusal": string(refusal)}
		} else if err != nil {
			t.Error(row.Name, err)
			continue
		}
		if !reflect.DeepEqual(answer, any(row.Answer)) {
			t.Errorf("%s\n got %v\nwant %v", row.Name, answer, row.Answer)
		}
	}
	for kind := range records {
		if !ran[kind] {
			t.Error("no row through", kind)
		}
		if _, err := run(facts{}, change{Kind: kind, Input: []byte(`{"more":1}`)}); !errors.Is(err, errInput) {
			t.Error(kind, err)
		}
	}
}

// The desktop's resume rows through the adapter: whether to resume, and in
// what order the folders are checked.
func TestResumeRowsThroughTheAdapter(t *testing.T) {
	var table struct {
		Cases []struct {
			Name   string         `json:"name"`
			Op     string         `json:"op"`
			Input  map[string]any `json:"input"`
			Answer map[string]any `json:"answer"`
		} `json:"cases"`
	}
	read(t, "connector-verdict-cases.json", &table)
	ran := map[string]int{}
	for _, row := range table.Cases {
		if row.Op != "resume" && row.Op != "order" {
			continue
		}
		ran[row.Op]++
		saved := row.Input["saved"].(map[string]any)
		facts := widen(saved["settings"].(map[string]any))
		step := facts["step"].(map[string]any)
		step["configured"], step["skipped"], step["visited"] = false, false, false
		step["reachable"], step["outcomeUnknown"] = saved["computerReachable"], saved["computerUnknown"]
		step["needsAction"], step["unavailable"] = nil, nil
		input := map[string]any{"environment": "preview", "buildEnvironment": "preview", "previousRunClean": true,
			"taskRoute": saved["taskRoute"], "pendingEdit": saved["pendingEdit"], "buildId": row.Input["buildId"]}
		if launch, ok := row.Input["launch"].(map[string]any); ok {
			for name, value := range launch {
				input[name] = value
			}
		}
		if input["buildId"] == nil {
			input["buildId"] = ""
		}
		answer, err := apply(t, facts, "resume", input)
		if err != nil {
			t.Fatal(row.Name, err)
		}
		key := "resume"
		if row.Op == "order" {
			key = "order"
		}
		got := answer.(map[string]any)[key]
		if !reflect.DeepEqual(got, row.Answer[key]) {
			t.Errorf("%s\n got %v\nwant %v", row.Name, got, row.Answer[key])
		}
	}
	if ran["resume"] == 0 || ran["order"] == 0 {
		t.Fatal("no rows", ran)
	}
}

// Farol asks about a running connector before it stops one, and after a marked
// folder's check the plan leaves that folder out.
func TestTheResumeQuestionsOfAMarkCheck(t *testing.T) {
	var table struct {
		Cases []struct {
			Name, Op string
			Input    map[string]any
		}
	}
	read(t, "connector-verdict-cases.json", &table)
	for _, row := range table.Cases {
		if row.Name != "resume: drained for an update" {
			continue
		}
		saved := row.Input["saved"].(map[string]any)
		facts := widen(saved["settings"].(map[string]any))
		step := facts["step"].(map[string]any)
		step["configured"], step["skipped"], step["visited"] = false, false, false
		step["reachable"], step["outcomeUnknown"] = saved["computerReachable"], true
		step["needsAction"], step["unavailable"] = nil, nil
		answer, err := apply(t, facts, "resumable", map[string]any{"taskRoute": false, "pendingEdit": false})
		if err != nil || !reflect.DeepEqual(answer, map[string]any{"resumable": true}) {
			t.Fatal(answer, err)
		}
		step["outcomeUnknown"] = false
		answer, err = apply(t, facts, "resume", map[string]any{"environment": "preview", "buildEnvironment": "preview",
			"previousRunClean": false, "checked": map[string]any{"restore": true}, "taskRoute": false,
			"pendingEdit": false, "buildId": "another"})
		if err != nil || !reflect.DeepEqual(answer, map[string]any{"resume": true, "order": []any{}}) {
			t.Fatal(answer, err)
		}
		return
	}
	t.Fatal("no row")
}
