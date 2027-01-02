package history

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRefusalMapsEveryFailurePath(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status string
		code   string
	}{
		{"handoff invalid", domain.ErrHandoffInvalid, "refused", "CHAT_HANDOFF_INVALID"},
		{"handoff refused", domain.ErrHandoffRefused, "refused", "CHAT_HANDOFF_REFUSED"},
		{"wrapped refusal", fmt.Errorf("wrapped: %w", domain.ErrHandoffRefused), "refused", "CHAT_HANDOFF_REFUSED"},
		{"other classified failure", domain.ErrHandoffUnknown, "unknown", "CHAT_HANDOFF_UNKNOWN"},
		{"wrapped other failure", fmt.Errorf("wrapped: %w", domain.ErrHandoffCancelled), "unknown", "CHAT_HANDOFF_CANCELLED"},
		{"unclassified error", errors.New("disk on fire"), "unknown", "CHAT_HISTORY_UNAVAILABLE"},
	} {
		for method, body := range map[string]string{
			"list":   `{"offset":0}`,
			"result": requestKey,
		} {
			s := &transcript{err: tc.err}
			out := call(t, s, method, body, "")
			if out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 || s.calls != 1 {
				t.Fatal("failure mapping changed", tc.name, method, out)
			}
		}
	}
}
