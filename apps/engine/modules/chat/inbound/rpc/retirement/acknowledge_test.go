package retirement

import (
	"slices"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/envelope"
)

func TestAcknowledgeEchoesTheAcknowledgedPublication(t *testing.T) {
	o := &owner{}
	body := `{"handoffId":"handoff-1","receiptDigest":"` + exactDigest + `"}`
	for _, request := range []envelope.Request{
		{Body: []byte(body)},
		{OperationID: "operation", Body: []byte(`{"handoffId":"handoff-1"}`)},
		{OperationID: "operation", Body: []byte(body[:len(body)-1] + `,"extra":true}`)},
	} {
		if out := call(t, o, "core.retirement.ack", request); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(string(request.Body), out)
		}
	}
	if o.acknowledged != nil {
		t.Fatal("a malformed request reached the owner")
	}
	request := envelope.Request{OperationID: "operation", Body: []byte(body)}
	out := call(t, o, "core.retirement.ack", request)
	want := `{"ackDigest":"02` + strings.Repeat("0", 62) + `","handoffId":"handoff-1","receiptDigest":"` + exactDigest + `"}`
	if out.Status != "ok" || !sameObject(t, out.Data, want) || !slices.Equal(o.acknowledged, []app.RetirementAcknowledgeCommand{{HandoffID: "handoff-1", ReceiptDigest: exactDigest}}) {
		t.Fatal("ACK", out, string(out.Data), o.acknowledged)
	}
	o.err = domainhandoff.Unknown
	if out = call(t, o, "core.retirement.ack", request); out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
		t.Fatal("unknown", out)
	}
}
