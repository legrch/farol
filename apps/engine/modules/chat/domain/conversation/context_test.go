package conversation

import "testing"

func TestContextSummaryValid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value ContextSummary
		want  bool
	}{
		{"a reported context", ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextActive}, true},
		{"a cleared context", ContextSummary{Presence: Cleared}, true},
		{"a cleared context with an epoch", ContextSummary{Presence: Cleared, Epoch: 1}, false},
		{"an epoch below one", ContextSummary{Presence: Reported, Epoch: 0, Phase: ContextActive}, false},
		{"an unknown phase", ContextSummary{Presence: Reported, Epoch: 1, Phase: "bogus"}, false},
		{"an unknown source", ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextActive, Source: "bogus"}, false},
	} {
		if got := tc.value.valid(); got != tc.want {
			t.Errorf("%s: valid() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
