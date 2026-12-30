package process

import "testing"

func TestConnectionRequiresProofForLegacyRecords(t *testing.T) {
	for _, tc := range []struct {
		stored, current string
		want            bool
	}{
		{"", "chatgpt", false}, {"chatgpt", "chatgpt", false}, {"", "other", false}, {"", "", false},
		{"other", "other", true}, {"chatgpt", "other", false}, {"other", "chatgpt", false},
		{"invalid id", "invalid id", false},
	} {
		if (ConnectorScope{ConnectionID: tc.stored}).BelongsTo(tc.current) != tc.want {
			t.Fatal(tc)
		}
	}
}
