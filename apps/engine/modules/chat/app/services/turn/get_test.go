package turn

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// A consumer compares the view to tell a turn that was replaced.
func TestTheViewOfATurnIsMadeOnce(t *testing.T) {
	r := newRegistry(t)
	admitted := r.create(t, "operation")
	made := 0
	view := func(live capability.LiveConversation) any {
		made++
		if r.gate.TryLock() {
			r.gate.Unlock()
			t.Error("the view was built outside the registry gate")
		}
		if live != r.chats.live {
			t.Error("the view of another conversation")
		}
		return new(int)
	}
	first, err := r.views.Get(admitted.Handle, view)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.views.Get(admitted.Handle, view)
	if err != nil || made != 1 || first != second || first.Conversation != second.Conversation || first.Binding != admitted.Binding {
		t.Fatal(first, second, made, err)
	}
}
