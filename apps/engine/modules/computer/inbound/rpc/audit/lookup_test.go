package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

const lookupBody = `{"writer":"w","requestId":"11111111-2222-4333-8444-555555555555","read":{"ownerId":"o","sessionId":"s","taskId":"t",` +
	`"taskEpoch":"1","participantId":"p","turnId":"u","generation":"1","callId":"c","workspaceId":"ws","relativePath":"a"}}`

func TestALookupRunsUnderTheCurrentPathAuthority(t *testing.T) {
	binding := strings.Repeat("a", 64)
	asked := 0
	granting := envelope.Method{Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
		asked++
		if r.RequestID != "r" || !strings.Contains(string(r.Body), `"relativePath":"a"`) {
			t.Error(r.RequestID, string(r.Body))
		}
		return &envelope.Outcome{Status: "ok", Data: []byte(`{"request":{},"diagnosticBinding":"` + binding + `"}`)}, nil
	}}
	log := openedWith(t, composed(&memory{}))
	call(t, log.Host(), "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Project"}]}`)
	if _, _, got := call(t, log.Socket(granting), "operation.log.lookup", lookupBody); text(got) != `{"status":"not_retained"}` || asked != 2 {
		t.Fatal(got, asked)
	}
	refusing := envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "refused", Code: "no"}, nil
	}}
	for _, authorize := range []envelope.Method{refusing, {}} {
		if _, _, got := call(t, log.Socket(authorize), "operation.log.lookup", lookupBody); got["status"] != "unavailable" {
			t.Fatal(got)
		}
	}
}
