package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestConversationsKeepTheGuardOfAnAuthorizedOne(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	refused, asked := errors.New("not now"), 0
	live, err := c.CreateAuthorized(ctx, input("1"), func(context.Context, capability.SendCurrent) error { asked++; return refused })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	// The refusal ends the turn unsent, which is no failure of Send.
	if err := live.Send(ctx, 100); err != nil || asked != 1 || len(b.sent) != 0 {
		t.Fatal(err, asked, b.sent)
	}
}
