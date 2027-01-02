package read

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestADiscardIsAnsweredByItsKind(t *testing.T) {
	body := wire.ChatReadonlyDiscard{OperationId: id}
	for _, row := range []struct {
		err    error
		status string
		code   string
		data   string
	}{
		{nil, "ok", "", `{"operationId":"` + id + `","next":"discarded"}`},
		{failure.New(failure.Unknown, "CHATGPT_TASK_REQUIRES_REVIEW"), "unknown", "CHATGPT_TASK_REQUIRES_REVIEW", ""},
		{failure.New(failure.Refused, "NO"), "refused", "NO", ""},
		{failure.New(failure.Unknown, "LOST"), "unknown", "LOST", ""},
		{failure.New(failure.Unavailable, "AWAY"), "unknown", "AWAY", ""},
		{errors.New("private detail"), "unknown", unconfirmed, ""},
	} {
		owner := &owned{
			err: row.err,
			discarded: readsvc.DiscardPreviewResult{
				ID:   id,
				Next: "discarded",
			},
		}
		if out := call(t, owner, "discard", "op", body); out.Status != row.status || out.Code != row.code || string(out.Data) != row.data || owner.said != (readsvc.DiscardPreviewCommand{ID: id}) {
			t.Error(row, out)
		}
	}
}

func TestDiscardNamesThePreviewAndItsRefusal(t *testing.T) {
	for next, code := range map[string]string{
		"blocked": "CHATGPT_CONVERSATION_REFUSED",
		"again":   "CHATGPT_TASK_IN_PROGRESS",
	} {
		owner := &owned{discarded: readsvc.DiscardPreviewResult{
			ID:   id,
			Next: next,
			Code: code,
		}}
		out := call(t, owner, "discard", "op", wire.ChatReadonlyDiscard{OperationId: id})
		if out.Status != "ok" || string(out.Data) != `{"operationId":"`+id+`","next":"`+next+`","code":"`+code+`"}` {
			t.Error(next, out)
		}
	}
}
