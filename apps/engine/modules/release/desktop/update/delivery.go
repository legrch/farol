package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// maximumBytes is the largest count a host number holds exactly.
const maximumBytes = 1<<53 - 1

// answer records what became of one taken effect. An answer for an effect not
// taken or already answered, of another kind, or of another shape changes
// nothing. It runs on the pipe reader, so answers and progress keep their order.
func (a *Adapter) answer() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ReleaseUpdateAnswer
		if !effect(r, "ReleaseUpdateAnswer", &body) {
			return envelope.InvalidRequest()
		}
		service := a.current()
		if service == nil {
			return notOpen()
		}
		id := envelope.Uint(body.Effect)
		kind, found := a.kindOf(id)
		if !found {
			return refused(codeNotOutstanding)
		}
		if string(kind) != body.Kind {
			return refused(codeMismatched)
		}
		answer, ok := decodeAnswer(kind, body.Body)
		if !ok {
			return refused(codeMismatched)
		}
		result, err := service.Answer(ctx, owner.AnswerCommand{Effect: id, Answer: answer})
		if err != nil {
			return failed(err)
		}
		switch result.Rejection {
		case rules.Applied:
			a.forget(id)
			return empty()
		case rules.NotOutstanding:
			a.forget(id)
			return refused(codeNotOutstanding)
		}
		return refused(codeMismatched)
	}}
}

// progress observes a taken download. Nothing is queued here: the rules limit how
// often a value is published and the service keeps one unread observation.
func (a *Adapter) progress() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ReleaseUpdateProgress
		if !effect(r, "ReleaseUpdateProgress", &body) {
			return envelope.InvalidRequest()
		}
		observed, ok := observation(body)
		if !ok {
			return envelope.InvalidRequest()
		}
		service := a.current()
		if service == nil {
			return notOpen()
		}
		result, err := service.Progress(ctx, owner.ProgressCommand{Effect: envelope.Uint(body.Effect), Progress: observed})
		if err != nil {
			return failed(err)
		}
		if result.Rejection != rules.Applied {
			return refused(codeNotOutstanding)
		}
		return empty()
	}}
}

// observation has both counts while transferring and none while verifying.
func observation(body wire.ReleaseUpdateProgress) (rules.Progress, bool) {
	out := rules.Progress{Stage: rules.Stage(body.Stage)}
	if out.Stage == rules.Verifying {
		return out, body.ReceivedBytes == nil && body.TotalBytes == nil
	}
	if body.ReceivedBytes == nil || body.TotalBytes == nil {
		return out, false
	}
	received, total := envelope.Uint(*body.ReceivedBytes), envelope.Uint(*body.TotalBytes)
	out.ReceivedBytes, out.TotalBytes = int64(received), int64(total)
	return out, received <= maximumBytes && total <= maximumBytes
}
