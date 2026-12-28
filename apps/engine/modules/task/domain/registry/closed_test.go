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
		{"running", []Task{{Lifecycle: Running}}, false},
		{"unknown", []Task{{Lifecycle: Unknown}}, false},
		{"running agent", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentRunning}}}, false},
		{"undelivered agent", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentCompleted, Delivery: DeliveryPending}}}, false},
		{"not applicable delivery", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentCompleted, Delivery: DeliveryNone}}}, false},
		{"acknowledged agent", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentCompleted, Delivery: DeliveryAcknowledged}}}, true},
		{"other agent unknown", []Task{{Lifecycle: Completed, Agent: AgentSummary{Presence: Reported, Phase: AgentUnknown}}}, true},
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
