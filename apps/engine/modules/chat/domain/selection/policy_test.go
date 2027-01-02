package selection

import "testing"

func TestCanonicalTaskPolicyBytes(t *testing.T) {
	effort := "high"
	policy := TaskPolicy{
		DefaultHarness: "b",
		Harnesses: map[string]TaskHarness{
			"b": {
				DefaultModel: "y",
				Models: map[string]TaskModel{
					"z": {Model: "fixture/z"},
					"y": {
						Model:         "fixture/y",
						DefaultEffort: &effort,
					},
				},
			},
			"a": {DefaultModel: "none"},
		},
	}
	const want = `["farol-task-policy/1","b",[["a","none",[]],["b","y",[["y","fixture/y","high"],["z","fixture/z",null]]]]]`
	if raw, err := CanonicalTaskPolicy(policy); err != nil || string(raw) != want {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	if raw, err := CanonicalTaskPolicy(TaskPolicy{}); err != nil || string(raw) != `["farol-task-policy/1","",[]]` {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
}
