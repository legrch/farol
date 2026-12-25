package browser

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/pkg/ipc"
)

func TestBrowserExchangeReplyValues(t *testing.T) {
	binding, verification := pinnedBinding(), pinnedVerification()
	verification.Observed.Effort.Source = "unknown"
	replies := []struct {
		kind string
		want bridge.Reply
	}{
		{"prepare", bridge.PreparedReply{Saved: true, Readiness: "ready", Binding: binding, Code: "PREPARED"}},
		{"verify-send", bridge.VerifiedReply{Verification: verification}},
		{"send", bridge.SentReply{Binding: binding, VerificationID: "evidence", Status: "not-sent", Code: "NOT_SENT"}},
		{"observe", bridge.ObservedReply{Events: []bridge.Observation{{ProviderConversationID: "provider", Binding: binding, Sequence: 18, ObservedAtMillis: 19, Kind: "accepted", Text: "text", Code: "CODE", UserTurnID: "user", ReplyID: "reply", SegmentID: "segment"}}, Gap: true}},
		{"cancel", bridge.CancelledReply{Binding: binding, Status: "requested", Code: "REQUESTED"}},
		{"dispose", bridge.DisposedReply{Lease: binding.Lease, Confirmed: true, Code: "DISPOSED"}},
	}
	for i, reply := range replies {
		body := pinnedReplyBytes[i]
		got, err := decodeReply(reply.kind, json.RawMessage(body))
		if err != nil || !reflect.DeepEqual(got, reply.want) {
			t.Fatalf("%s: %v\n%#v", reply.kind, err, got)
		}
		padded := json.RawMessage(body + strings.Repeat(" ", ipc.MaxFrameBytes/2))
		if _, err := decodeReply(reply.kind, padded); err == nil || err.Error() != "browser_reply_invalid" {
			t.Fatal(reply.kind, "oversized reply", err)
		}
		if _, err := decodeReply(reply.kind, json.RawMessage(`{}`)); err == nil {
			t.Fatal(reply.kind, "empty reply decoded")
		}
	}
	duplicate := strings.Replace(pinnedReplyBytes[5], `"confirmed":true`, `"confirmed":false,"confirmed":true`, 1)
	if _, err := decodeReply("dispose", json.RawMessage(duplicate)); err == nil || err.Error() != "browser_reply_invalid" {
		t.Fatal("duplicate key", err)
	}
	if _, err := decodeReply("other", json.RawMessage(`{}`)); err == nil || err.Error() != "browser_reply_invalid" {
		t.Fatal("unknown kind", err)
	}
}

var pinnedReplyBytes = []string{
	`{"saved":true,"readiness":"ready","binding":` + pinnedBindingJSON + `,"code":"PREPARED"}`,
	`{"verification":` + pinnedVerificationJSON + `}`,
	`{"binding":` + pinnedBindingJSON + `,"verificationId":"evidence","status":"not-sent","code":"NOT_SENT"}`,
	`{"events":[{"binding":` + pinnedBindingJSON + `,"sequence":"18","observedAtMillis":"19","kind":"accepted","text":"text","code":"CODE","userTurnId":"user","replyId":"reply","segmentId":"segment","providerConversationId":"provider"}],"gap":true}`,
	`{"binding":` + pinnedBindingJSON + `,"status":"requested","code":"REQUESTED"}`,
	`{"lease":` + pinnedLeaseJSON + `,"confirmed":true,"code":"DISPOSED"}`,
}
