package intent

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
)

func TestSendWithoutALiveCapabilityHasNoAccountFacts(t *testing.T) {
	s := &send{current: &conversation.SendCurrent{}}
	if v, err := s.AccountSnapshot(context.Background()); v != nil || err == nil {
		t.Fatal(v, err)
	}
}
