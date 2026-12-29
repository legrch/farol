package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// A consumer compares the view to tell a turn that was replaced.
func TestTheViewOfATurnIsMadeOnce(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	admitted := r.create(t, "operation")
	made := 0
	view := func(live capability.LiveConversation) any {
		made++
		if live != r.chats.live {
			t.Error("the view of another conversation")
		}
		return new(int)
	}
	first, err := r.Get(ctx, GetQuery{Handle: admitted.Handle, View: view})
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Get(ctx, GetQuery{Handle: admitted.Handle, View: view})
	if err != nil || made != 1 || first.View != second.View || first.Binding != admitted.Binding {
		t.Fatal(first, second, made, err)
	}
}
