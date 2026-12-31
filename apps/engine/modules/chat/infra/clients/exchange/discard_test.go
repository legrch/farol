package exchange

import (
	"context"
	"testing"
)

// A reply that nobody can read spends the command it names and no other.
func TestADiscardedCommandTakesNoReply(t *testing.T) {
	b, _, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	if b.Discard("other") || !b.Discard(call.ID) || b.Discard(call.ID) {
		t.Fatal("wrong command spent")
	}
	browserError(t, awaitBrowserCall(t, done).err, "browser_reply_invalid")
}
