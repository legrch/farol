package retirement

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	"github.com/legrch/farol/pkg/envelope"
)

func TestPrepareAdmitsOneWellFormedRequest(t *testing.T) {
	o := &owner{}
	for _, request := range []envelope.Request{
		{Body: []byte(`{"handoffId":"handoff-1"}`)},
		{OperationID: "operation", Body: []byte(`{}`)},
		{OperationID: "operation", Body: []byte(`{"handoffId":"handoff-1","handoffId":"handoff-2"}`)},
		{OperationID: "operation", Body: []byte(`{"handoffId":"handoff-1","extra":true}`)},
	} {
		if out := call(t, o, "core.retirement.prepare", request); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(string(request.Body), out)
		}
	}
	if o.prepared != nil {
		t.Fatal("a malformed request reached the owner")
	}
	request := envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{"handoffId":"handoff-1"}`),
	}
	out := call(t, o, "core.retirement.prepare", request)
	if out.Status != "ok" || string(out.Data) != `{"handoffId":"handoff-1","receiptDigest":"`+exactDigest+`"}` || !slices.Equal(o.prepared, []retirementsvc.PrepareRetirementCommand{{HandoffID: "handoff-1"}}) {
		t.Fatal("prepare", out, o.prepared)
	}
	o.err = domain.ErrHandoffRefused
	if out = call(t, o, "core.retirement.prepare", request); out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" || out.Data != nil {
		t.Fatal("refusal", out)
	}
}
