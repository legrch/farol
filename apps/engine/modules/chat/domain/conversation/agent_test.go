package conversation

import "testing"

func TestAgentSummaryValid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value AgentSummary
		want  bool
	}{
		{"a reported agent", summary(AgentRunning, DeliveryNone), true},
		{"a cleared agent", AgentSummary{Presence: Cleared}, true},
		{"a cleared agent with a field", AgentSummary{
			Presence: Cleared,
			Binding:  "x",
		}, false},
		{"an unknown phase", AgentSummary{
			Presence: Reported,
			Phase:    "bogus",
		}, false},
		{"an unknown delivery", AgentSummary{
			Presence: Reported,
			Phase:    AgentRunning,
			Delivery: "bogus",
		}, false},
		{"an unknown enforcement", AgentSummary{
			Presence:    Reported,
			Phase:       AgentRunning,
			Enforcement: "bogus",
		}, false},
	} {
		if got := tc.value.valid(); got != tc.want {
			t.Errorf("%s: valid() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
