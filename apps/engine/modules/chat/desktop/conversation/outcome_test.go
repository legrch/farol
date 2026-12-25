package conversation

import (
	"errors"
	"fmt"
	"testing"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestOutcomeMapsEveryFailurePath(t *testing.T) {
	failure := func(code string) error {
		return &conversationct.Failure{Code: code, Source: "chat-history", Retry: "never"}
	}
	for _, tc := range []struct {
		name   string
		err    error
		status string
		code   string
	}{
		{"handoff invalid", failure("CHAT_HANDOFF_INVALID"), "refused", "CHAT_HANDOFF_INVALID"},
		{"handoff refused", failure("CHAT_HANDOFF_REFUSED"), "refused", "CHAT_HANDOFF_REFUSED"},
		{"wrapped refusal", fmt.Errorf("wrapped: %w", failure("CHAT_HANDOFF_REFUSED")), "refused", "CHAT_HANDOFF_REFUSED"},
		{"other classified failure", failure("CHAT_HANDOFF_UNAVAILABLE"), "unknown", "CHAT_HANDOFF_UNAVAILABLE"},
		{"history unavailable failure", failure("CHAT_HISTORY_UNAVAILABLE"), "unknown", "CHAT_HISTORY_UNAVAILABLE"},
		{"wrapped other failure", fmt.Errorf("wrapped: %w", failure("CHAT_HANDOFF_STALE")), "unknown", "CHAT_HANDOFF_STALE"},
		{"unclassified error", errors.New("disk on fire"), "unknown", "CHAT_HISTORY_UNAVAILABLE"},
	} {
		for method, body := range map[string]string{"list": `{"offset":0}`, "result": requestKey} {
			s := &history{err: tc.err}
			out := call(t, s, method, body, "")
			if out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 || s.calls != 1 {
				t.Fatal("failure mapping changed", tc.name, method, out)
			}
		}
	}
}
