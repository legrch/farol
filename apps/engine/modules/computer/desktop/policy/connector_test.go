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
