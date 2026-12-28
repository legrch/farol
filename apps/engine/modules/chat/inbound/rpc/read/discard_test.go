package read

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestADiscardIsAnsweredByItsKind(t *testing.T) {
	body := wire.ChatReadonlyDiscard{OperationId: id}
	for _, row := range []struct {
		err                error
		status, code, data string
	}{
		{nil, "ok", "", "{}"},
		{failure.New(failure.Refused, "NO"), "refused", "NO", ""},
		{failure.New(failure.Unknown, "LOST"), "unknown", "LOST", ""},
		{failure.New(failure.Unavailable, "AWAY"), "unknown", "AWAY", ""},
		{errors.New("private detail"), "unknown", unconfirmed, ""},
	} {
		owner := &owned{err: row.err}
		if out := call(t, owner, "discard", "op", body); out.Status != row.status || out.Code != row.code || string(out.Data) != row.data || owner.said != (service.DiscardCommand{ID: id}) {
			t.Error(row, out)
		}
	}
}
