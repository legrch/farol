//go:build darwin || linux

package conversation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

func TestHistoryRefusesTypedNilReaderLikeAMissingOne(t *testing.T) {
	var missing *handoff.HistoryReader
	f := newRetainedFixture(t)
	for name, history := range map[string]*conversation.History{"nil": nil, "no reader": conversation.NewHistory(nil), "typed nil": conversation.NewHistory(missing)} {
		handle, err := f.facade.ContinueRetainedAuthorized(context.Background(), history, "conversation", f.input, retainedGuard)
		var failure *conversation.Failure
		if handle != nil || !errors.As(err, &failure) || failure.Code != string(handoff.Refused) || failure.Source != "chat-history" || failure.Retry != "never" {
			t.Fatal(name, handle, err)
		}
	}
}
