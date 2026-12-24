package codec

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The full bytes are pinned by the lifecycle owner's digest input tests; this
// pins which value goes where.
func TestTurnIntentsCarryEveryValue(t *testing.T) {
	binding := turn.TurnBinding{OperationID: "operation"}
	target := conversation.Target{ConversationID: "target"}
	predecessor := capability.HistoryPredecessorView{ResultID: "result"}
	plain, err := (Lifecycle{}).TurnIntent(binding, target, "prompt")
	retained, retainedErr := (Lifecycle{}).RetainedIntent(binding, target, "prompt", predecessor)
	if err != nil || retainedErr != nil {
		t.Fatal(err, retainedErr)
	}
	for name, raw := range map[string][]byte{`{"Version":1,"Binding":{`: plain, `{"Version":2,"Binding":{`: retained} {
		for _, part := range []string{`"OperationID":"operation"`, `},"Target":{`, `"ConversationID":"target"`, `},"Prompt":"prompt"`} {
			if !strings.HasPrefix(string(raw), name) || !strings.Contains(string(raw), part) {
				t.Errorf("changed bytes, want %s: %s", part, raw)
			}
		}
	}
	if !strings.HasSuffix(string(plain), `,"Prompt":"prompt"}`) || !strings.Contains(string(retained), `,"Prompt":"prompt","Predecessor":{`) || !strings.Contains(string(retained), `"ResultID":"result"`) {
		t.Fatalf("changed bytes:\n%s\n%s", plain, retained)
	}
}
