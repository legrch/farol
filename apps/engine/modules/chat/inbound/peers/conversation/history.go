package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
)

// History is the read provenance of a retained continuation: the exact reader
// whose predecessor ContinueRetainedAuthorized admits after.
type History struct{ reader histories }

// histories is what History asks of the retained-result reader.
type histories interface {
	Predecessor(context.Context, string) (capability.HistoryPredecessor, error)
}

func NewHistory(reader histories) *History {
	// A nil reader must stay absent so that a continuation refuses it.
	if reader == (*handoff.HistoryReader)(nil) {
		return &History{}
	}
	return &History{reader: reader}
}

func historyFailure(err error) error {
	if err == nil {
		return nil
	}
	code := "CHAT_HISTORY_UNAVAILABLE"
	var classified handoff.Code
	if errors.As(err, &classified) {
		code = string(classified)
	}
	return &Failure{Code: code, Source: "chat-history", Retry: "never"}
}
