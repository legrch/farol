package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

func TestRemoveAnswersWhatTheStoreProved(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		answer repo.SavedConversationWrite
		want   error
		kind   failure.Kind
		state  string
	}{
		{repo.SavedConversationWritten, nil, 0, "new"},
		{repo.SavedConversationRefused, ErrUnavailable, failure.Refused, "retained"},
		{repo.SavedConversationUnproven, ErrUnconfirmed, failure.Unknown, "unavailable"},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.answer = row.answer
		got, err := service.Remove(ctx, RemoveCommand{})
		if row.want == nil {
			if err != nil || got.State != "new" || d.record != nil {
				t.Error(row.answer, got, err)
			}
		} else if got != nil || !errors.Is(err, row.want) || failure.Of(err) != row.kind {
			t.Error(row.answer, got, err)
		}
		known, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || string(known.State) != row.state {
			t.Error(row.answer, known, err)
		}
	}
}
