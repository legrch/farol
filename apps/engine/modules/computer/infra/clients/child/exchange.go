//go:build darwin || linux

package child

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
)

// ask makes one request with an effect and reads its answer of that shape.
func (e *engine) ask(ctx context.Context, method string, body any, shape string, answer any) error {
	data, err := e.done(ctx, method, profile.NewID(), body)
	if err != nil {
		return err
	}
	if wire.Validate(shape, data) != nil || json.Unmarshal(data, answer) != nil {
		return failure.New(failure.Unknown, codeAnswer)
	}
	return nil
}

// done is the data of a request that the engine carried out.
func (e *engine) done(ctx context.Context, method, operation string, body any) ([]byte, error) {
	response, err := e.call(ctx, method, operation, body)
	if err != nil {
		return nil, err
	}
	if response.Result == nil || response.Result.Status != "ok" {
		return nil, failure.New(failure.Unknown, codeAnswer)
	}
	return response.Result.Data, nil
}

// call sends one request and waits for the answer that carries its ID. A ctx
// that ended sends nothing.
func (e *engine) call(ctx context.Context, method, operation string, body any) (wire.Response, error) {
	var none wire.Response
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if e.cut {
		return none, clientport.ErrEngineSilent
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return none, err
	}
	e.sent++
	id := "desktop-call:" + e.nonce + ":" + strconv.Itoa(e.sent)
	request := wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context: e.context,
			Body:    raw,
		},
	}
	if operation != "" {
		request.Params.OperationId = &operation
	}
	data, err := json.Marshal(request)
	if err != nil {
		return none, err
	}
	// An engine that already refused and left still has its answer to be read.
	written := e.write(ctx, data)
	for {
		select {
		case frame, open := <-e.frames:
			if !open {
				return none, errors.Join(clientport.ErrEngineSilent, written)
			}
			var response wire.Response
			if ipc.ValidateJSON(frame) != nil || wire.Validate("Response", frame) != nil || json.Unmarshal(frame, &response) != nil {
				return none, failure.New(failure.Unknown, codeAnswer)
			}
			if response.Id == nil || *response.Id != id {
				continue
			}
			if response.Result != nil && !e.answers(*response.Result, id, operation) {
				return none, failure.New(failure.Unknown, codeAnswer)
			}
			return response, nil
		case <-ctx.Done():
			return none, ctx.Err()
		}
	}
}

// write sends one frame. An engine that does not read its input holds the write
// no longer than ctx.
func (e *engine) write(ctx context.Context, frame []byte) error {
	expired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(expired)
		_ = e.input.SetWriteDeadline(time.Unix(1, 0))
	})
	err := ipc.WriteFrame(e.input, frame)
	if !stop() {
		// The limit was this frame's alone.
		<-expired
		_ = e.input.SetWriteDeadline(time.Time{})
	}
	e.cut = err != nil
	return err
}

// answers reports whether an outcome is that of this request to this backend, as
// the desktop judges it. Another one proves nothing of what was asked.
func (e *engine) answers(outcome wire.Outcome, id, operation string) bool {
	given := ""
	if outcome.OperationId != nil {
		given = *outcome.OperationId
	}
	return outcome.RequestId == id && given == operation && (e.context == nil || outcome.Context == *e.context)
}

// pad is a time in milliseconds in the 13 digits a writer's name begins with.
func pad(millis int64) string {
	text := strconv.FormatInt(millis, 10)
	return strings.Repeat("0", max(0, 13-len(text))) + text
}
