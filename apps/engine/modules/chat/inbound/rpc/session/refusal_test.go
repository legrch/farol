package session

import (
	"context"
	"errors"
	"testing"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/pkg/envelope"
)

func TestCloseMapsEveryFailure(t *testing.T) {
	for err, want := range map[error]envelope.Outcome{
		sessionsvc.Refused:     {Status: "refused", Code: "FRESH_SESSION_CLOSE_REFUSED"},
		sessionsvc.Unconfirmed: {Status: "unknown", Code: "FRESH_SESSION_DRAIN_UNCONFIRMED"},
		errors.New("lost"):     {Status: "unknown", Code: "FRESH_SESSION_DRAIN_UNCONFIRMED"},
	} {
		out, failed := served(t, &owner{err: err})["core.fresh.close"].Handle(context.Background(), envelope.Request{
			OperationID: "operation",
			Body:        []byte(`{}`),
		})
		if failed != nil || out.Status != want.Status || out.Code != want.Code || out.Data != nil {
			t.Fatal(err, out, failed)
		}
	}
}

func TestUnconfirmedIsUnknown(t *testing.T) {
	out := Unconfirmed()
	if out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" || out.Data != nil {
		t.Fatal(out)
	}
}
