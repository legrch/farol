package connector

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// send writes one request in its turn. Every error it returns is a refusal from
// before the write; a write that fails leaves the outcome in entry.reply. A caller
// that leaves during the write does not interrupt it: a cut frame would end the
// connection, and with it every call of the others. A peer that takes no frame
// ends it by the time that each request has for its answer.
func (s *session) send(ctx context.Context, entry *pending, body []byte) error {
	cancelled := func() error { return failure.Wrap(failure.Refused, codeCancelled, ctx.Err()) }
	if ctx.Err() != nil {
		return cancelled()
	}
	if !s.free(entry) {
		if err := s.queued(ctx, entry); err != nil {
			return err
		}
	}
	writing := false
	defer func() {
		if !writing {
			<-s.turn
		}
	}()
	if s.sequence == ^uint64(0) {
		return failure.New(failure.Unavailable, codeBusy)
	}
	entry.sequence = s.sequence + 1
	id := s.requestID(entry.sequence)
	current := wire.Context{
		ProfileId:         s.binding.ProfileId,
		BackendGeneration: s.binding.BackendGeneration,
	}
	request := wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  entry.method,
		Params: wire.Call{
			Context: &current,
			Body:    body,
		},
	}
	if entry.operationID != "" {
		request.Params.OperationId = &entry.operationID
	}
	encoded, err := compact(request)
	if err != nil || len(encoded) > ipc.MaxFrameBytes || wire.Validate("Request", encoded) != nil {
		return failure.New(failure.Refused, codeRequest)
	}
	if err := s.admit(ctx, id, entry); err != nil {
		return err
	}
	s.sequence++
	if entry.placed != nil {
		entry.placed()
	}
	go s.expire(entry)
	writing = true
	written := make(chan struct{})
	go func() {
		defer close(written)
		defer func() { <-s.turn }()
		if ipc.WriteFrame(s.conn, encoded) != nil {
			// Part of the frame may be out, so the stream cannot go on.
			s.end(failure.New(failure.Unknown, codeTransport))
		}
	}()
	select {
	case <-written:
	case <-ctx.Done():
	}
	return nil
}

// free takes the turn where nothing has to be waited for.
func (s *session) free(entry *pending) bool {
	if entry.after != nil {
		select {
		case <-entry.after:
		default:
			return false
		}
	}
	select {
	case s.turn <- struct{}{}:
		return true
	default:
		return false
	}
}

// queued waits, but not for long, for the request that comes before this one
// and while another is written: a peer that does not read must not hold up every
// caller. Nothing of this one is sent.
func (s *session) queued(ctx context.Context, entry *pending) error {
	due, stop := s.timers.Timer(turnTime)
	defer stop()
	after, turn := entry.after, s.turn
	if after != nil {
		turn = nil
	}
	for {
		select {
		case <-after:
			after, turn = nil, s.turn
		case turn <- struct{}{}:
			return nil
		case <-ctx.Done():
			return failure.Wrap(failure.Refused, codeCancelled, ctx.Err())
		case <-entry.withdrawn:
			return failure.New(failure.Refused, codeCancelled)
		case <-s.done:
			return failure.New(failure.Unavailable, codeUnavailable)
		case <-due:
			return failure.New(failure.Unavailable, codeBusy)
		}
	}
}

// compact writes a value without the escapes for HTML: the engine bounds a body
// by its bytes, so it gets those that the caller counted.
func compact(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), err
}

// admit registers a request that is about to be written.
func (s *session) admit(ctx context.Context, id string, entry *pending) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		return failure.Wrap(failure.Refused, codeCancelled, ctx.Err())
	case s.ended != nil:
		return failure.New(failure.Unavailable, codeUnavailable)
	case s.left, s.leaving && entry.method != methodLeave:
		return failure.New(failure.Refused, codeLeft)
	}
	// Before the limit: whoever is told that there is no room may try again under
	// a new operation ID, which repeats an effect that is still under way.
	if entry.operationID != "" {
		for _, other := range s.pending {
			if other.operationID == entry.operationID {
				return failure.New(failure.Refused, codeDuplicate)
			}
		}
	}
	if len(s.pending) >= unanswered {
		return failure.New(failure.Unavailable, codeBusy)
	}
	// Asked last: from here on the request is written.
	select {
	case <-entry.withdrawn:
		return failure.New(failure.Refused, codeCancelled)
	default:
	}
	s.pending[id] = entry
	s.left = s.left || entry.method == methodLeave
	return nil
}
