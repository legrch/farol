package history

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRefusalMapsEveryFailurePath(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status string
		code   string
	}{
		{"handoff invalid", handoff.Invalid, "refused", "CHAT_HANDOFF_INVALID"},
		{"handoff refused", handoff.Refused, "refused", "CHAT_HANDOFF_REFUSED"},
		{"wrapped refusal", fmt.Errorf("wrapped: %w", handoff.Refused), "refused", "CHAT_HANDOFF_REFUSED"},
		{"other classified failure", handoff.Unknown, "unknown", "CHAT_HANDOFF_UNKNOWN"},
		{"wrapped other failure", fmt.Errorf("wrapped: %w", domainhandoff.Cancelled), "unknown", "CHAT_HANDOFF_CANCELLED"},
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
