package lifecycle

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestConversationRetentionUsesStagedTerminalState(t *testing.T) {
	s, b, _, retained := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("original-user", "original-reply", "Exact retained answer.")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	var captured repoport.RetainResultParams
	retained.hook = func(r repoport.RetainResultParams) {
		// The previous live projection is deliberately incomplete until the
		// terminal journal publication succeeds. Retention must use its candidate.
		if c.handle.output.Complete() {
			t.Fatal("terminal state exposed before retention")
		}
		captured = r
	}
	observeOK(t, c)
	result, err := c.Result(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := captured.Conversation
	if captured.Binding != result.Binding || captured.Result.ID != result.ResultID || string(captured.Payload) != result.Text ||
		m.ProviderConversationID != result.ProviderConversationID || m.ProviderUserTurnID != "original-user" || m.ProviderReplyID != "original-reply" ||
		m.Requested != result.Requested || m.Observed != result.Observed || m.Evidence != result.Evidence || !m.Complete || !result.Complete {
		t.Fatal("retained terminal envelope differs from committed result")
	}
	if retained.calls != 1 || len(b.sent) != 1 {
		t.Fatal("retention caused extra work")
	}
}
