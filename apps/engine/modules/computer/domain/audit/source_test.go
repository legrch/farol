package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestClientSourceAndShellModel(t *testing.T) {
	for _, tc := range []struct {
		client identity.Client
		source Source
		model  string
	}{
		{identity.ChatGPT, "ChatGPT", "chatgpt"},
		{identity.ClaudeLocal, "Claude", "claude"},
		{"unknown", "", ""},
		{"", "", ""},
	} {
		got := SourceOf(tc.client)
		if got != tc.source || got.ModelID() != tc.model {
			t.Errorf("%q gave %q and %q", tc.client, got, got.ModelID())
		}
	}
}
