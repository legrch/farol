package registry

import "testing"

func TestOfflineDrained(t *testing.T) {
	tests := []struct {
		name  string
		tasks []Task
		want  bool
	}{
		{"empty", nil, true},
		{"idle", []Task{{Lifecycle: Idle}}, true},
		{"completed retained", []Task{{Lifecycle: Completed, Pinned: true}}, true},
		{"cancelled", []Task{{Lifecycle: Cancelled}}, true},
		{"failed", []Task{{Lifecycle: Failed}}, true},
		{"agent of an earlier version", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentRunning}}}, true},
		{"running", []Task{{Lifecycle: Running}}, false},
		{"unknown", []Task{{Lifecycle: Unknown}}, false},
		{"one blocking among retained", []Task{{Lifecycle: Completed}, {Lifecycle: Running}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Stored{Tasks: tt.tasks}).Drained(); got != tt.want {
				t.Fatalf("Drained() = %v, want %v", got, tt.want)
			}
		})
	}
}
