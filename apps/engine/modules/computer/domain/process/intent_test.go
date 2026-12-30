package process

import "testing"

func TestConnectionIsRequiredExceptInStoredChatGPTRecords(t *testing.T) {
	for _, tc := range []struct {
		stored, current string
		want            bool
	}{
		{"", "chatgpt", true}, {"", "other", false}, {"", "", false},
		{"other", "other", true}, {"chatgpt", "other", false}, {"other", "chatgpt", false},
		{"invalid id", "invalid id", false},
	} {
		if (ConnectorScope{ConnectionID: tc.stored}).BelongsTo(tc.current) != tc.want {
			t.Fatal(tc)
		}
	}
}
