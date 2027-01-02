package turn

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An unknown result ID is the owner's failure, returned unclassified.
func TestAnUnknownResultStaysUnknown(t *testing.T) {
	f, h := wired(t)
	out, err := f.call(t, "chat.conversation.result.ack", "result-ack", wire.ChatResultAck{
		HandleId: h.HandleId,
		ResultId: "not-a-result",
	})
	var code domain.TurnCode
	if out != nil || !errors.As(err, &code) {
		t.Fatal(out, err)
	}
}
