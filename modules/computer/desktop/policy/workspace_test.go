package policy

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/settings"
)

// The desktop rows through the adapter's own decoding and spelling. The rows
// where Go answers otherwise on purpose are replayed by the domain.
func TestSettingsRowsThroughTheAdapter(t *testing.T) {
	var table struct {
		Cases []struct {
			Name    string         `json:"name"`
			State   map[string]any `json:"state"`
			Command map[string]any `json:"command"`
			Refusal string         `json:"refusal"`
			Patch   map[string]any `json:"patch"`
			Differs string         `json:"difference"`
		} `json:"cases"`
	}
	read(t, "computer-settings-cases.json", &table)
	for _, row := range table.Cases {
		if row.Differs != "" {
			continue
		}
		kind := row.Command["kind"].(string)
		delete(row.Command, "kind")
		facts := row.State
		if connector, ok := row.Command["connector"].(map[string]any); ok {
			delete(row.Command, "connector")
			record := map[string]any{}
			if connector["runtime"] != nil && connector["runtime"] != "" {
				record["runtime"] = map[string]any{"state": connector["runtime"]}
			}
			record["appVerificationPending"] = connector["appPending"]
			facts["connector"] = record
			facts["connect"] = map[string]any{"outcomeUnknown": connector["connectUnknown"]}
		}
		answer, err := apply(t, facts, kind, row.Command)
		var refusal settings.Refusal
		if errors.As(err, &refusal) {
			if string(refusal) != row.Refusal {
				t.Error(row.Name, refusal, row.Refusal)
			}
			continue
		}
		if err != nil || row.Refusal != "" {
			t.Error(row.Name, err, row.Refusal)
			continue
		}
		if row.Patch != nil && !reflect.DeepEqual(answer, any(row.Patch)) {
			t.Errorf("%s\n got %v\nwant %v", row.Name, answer, row.Patch)
		}
	}
}

func read(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile("../../../../tests/fixtures/" + name)
	if err == nil {
		err = json.Unmarshal(raw, into)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func apply(t *testing.T, document any, kind string, input any) (any, error) {
	t.Helper()
	var saved facts
	if err := strict(text(t, document), &saved); err != nil {
		t.Fatal(kind, string(text(t, document)), err)
	}
	answer, err := run(saved, change{Kind: kind, Now: "2026-12-23T10:00:00.000Z", Input: text(t, input)})
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(text(t, answer), &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func TestEveryChoiceRefusesAnotherShape(t *testing.T) {
	for kind := range choices {
		if _, err := run(facts{}, change{Kind: kind, Input: []byte(`{"more":1}`)}); !errors.Is(err, errInput) {
			t.Error(kind, err)
		}
	}
}

// The wire has no plain confirmation: the mark leaves only through the guard.
func TestTheMarkLeavesOnlyThroughTheGuard(t *testing.T) {
	binding := map[string]any{"operationId": "a", "workspaceId": "w", "relativePath": "p", "beforeSha256": "s", "computerGeneration": 3}
	marked := map[string]any{"revision": 2, "computer": map[string]any{"generation": 3}, "step": map[string]any{"outcomeUnknown": true}}
	asked := func(publication string) map[string]any {
		return map[string]any{"original": binding, "open": []any{binding}, "revision": 2, "phase": "completed", "publication": publication}
	}
	answer, err := apply(t, marked, "reconcile", asked("durable"))
	if err != nil || answer.(map[string]any)["step"].(map[string]any)["outcomeUnknown"] != false {
		t.Fatal(answer, err)
	}
	if _, err := apply(t, marked, "reconcile", asked("memory_only")); !errors.Is(err, settings.InputInvalid) {
		t.Fatal("a memory-only outcome confirmed", err)
	}
}
