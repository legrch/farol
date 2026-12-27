package connector

import (
	"context"
	"encoding/json"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// send writes one request in its turn. Every error it returns before the write
// is a refusal; a write that fails leaves the outcome in entry.reply.
func (s *session) send(ctx context.Context, entry *pending, body []byte) error {
	cancelled := func() error { return failure.Wrap(failure.Refused, codeCancelled, ctx.Err()) }
	if ctx.Err() != nil {
		return cancelled()
	}
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return cancelled()
	case <-s.done:
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	defer func() { <-s.turn }()
	if s.sequence == ^uint64(0) {
		return failure.New(failure.Unavailable, codeBusy)
	}
	entry.sequence = s.sequence + 1
	id := s.requestID(entry.sequence)
	current := wire.Context{ProfileId: s.binding.ProfileId, BackendGeneration: s.binding.BackendGeneration}
	request := wire.Request{Jsonrpc: "2.0", Id: id, Method: entry.method, Params: wire.Call{Context: &current, Body: body}}
	if entry.operationID != "" {
		request.Params.OperationId = &entry.operationID
	}
	encoded, err := json.Marshal(request)
	if err != nil || len(encoded) > ipc.MaxFrameBytes || wire.Validate("Request", encoded) != nil {
		return failure.New(failure.Refused, codeRequest)
	}
	// The write is interrupted by the context from here on.
	if s.conn.SetWriteDeadline(time.Time{}) != nil {
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	if err := s.admit(ctx, id, entry); err != nil {
		return err
	}
	s.sequence++
	go s.expire(entry)
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = s.conn.SetWriteDeadline(time.Unix(1, 0))
		close(interrupted)
	})
	err = ipc.WriteFrame(s.conn, encoded)
	if !stop() {
		<-interrupted
	}
	if err != nil {
		// Part of the frame may be out, so the stream cannot go on.
		s.end(failure.New(failure.Unknown, codeTransport))
	}
	return nil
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
	case len(s.pending) >= unanswered:
		return failure.New(failure.Unavailable, codeBusy)
	}
	if entry.operationID != "" {
		for _, other := range s.pending {
			if other.operationID == entry.operationID {
				return failure.New(failure.Refused, codeDuplicate)
			}
		}
	}
	s.pending[id] = entry
	s.left = s.left || entry.method == methodLeave
	return nil
}
