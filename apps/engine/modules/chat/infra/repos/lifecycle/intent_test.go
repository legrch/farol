package lifecycle

import (
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The full bytes are pinned by the lifecycle owner's digest input tests; this
// pins which value goes where.
func TestTurnIntentsCarryEveryValue(t *testing.T) {
	binding := turn.TurnBinding{OperationID: "operation"}
	target := conversation.Target{ConversationID: "target"}
	plain, err := (Codec{}).EncodeTurnIntent(repoport.EncodeTurnIntentParams{
		Binding: binding,
		Target:  target,
		Prompt:  "prompt",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"OperationID":"operation"`, `},"Target":{`, `"ConversationID":"target"`, `},"Prompt":"prompt"`} {
		if !strings.HasPrefix(string(plain), `{"Version":1,"Binding":{`) || !strings.Contains(string(plain), part) {
			t.Errorf("changed bytes, want %s: %s", part, plain)
		}
	}
	if !strings.HasSuffix(string(plain), `,"Prompt":"prompt"}`) {
		t.Fatalf("changed bytes:\n%s", plain)
	}
}
