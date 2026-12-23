package operation

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestReadAnswersWhatIsStored(t *testing.T) {
	h := started(t, private(t))
	var none, found wire.ChatOperationFound
	h.ok("chat.operation.read", `{}`, "ChatOperationFound", &none)
	h.record("chat.operation.prepare", previews)
	h.ok("chat.operation.read", `{}`, "ChatOperationFound", &found)
	if none.Record != nil || found.Record == nil || found.Record.Phase != "prepared" {
		t.Fatal(none, found)
	}
	h.refused("chat.operation.read", `{"attempt":"`+one+`x"}`, "invalid_ingress_request")
}
