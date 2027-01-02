package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// sharedCalls bounds the Shared calls one connection runs at once, as many as
// a reciprocal exchange keeps under way. What a call holds is bounded for the
// engine by its owner, as the filesystem bounds its searches.
const sharedCalls = 8

// readAhead bounds the calls that wait for their turn on a connection with an
// Ahead method, which is found behind them. Its client leaves no more than this
// many unanswered.
const readAhead = 32

// arrival is one request as it was admitted, or why no more is read.
type arrival struct {
	response wire.Response
	call     *invocation
	err      error
}

// Serve owns the supplied pipe endpoints for its lifetime. Cancellation closes
// those exact endpoints to interrupt blocked IO and propagates to the handler;
// it does not establish cancellation of module-owned OS/provider work.
func (s *Server) Serve(parent context.Context, in io.ReadCloser, out io.WriteCloser) (result error) {
	ctx, cancel := context.WithCancel(parent)
	var closed sync.Once
	closePipes := func() { closed.Do(func() { _ = in.Close(); _ = out.Close() }) }
	var workers sync.WaitGroup
	var output sync.Mutex
	var outputErr error
	// left: the peer closed its pipe, and an owner was told of it.
	var left atomic.Bool
	// Bound outstanding reciprocal calls without blocking the reader that must
	// accept their completion. Saturation refuses before invoking any owner.
	pending := make(chan struct{}, 32)
	places := make(chan struct{}, sharedCalls)
	var shared sync.WaitGroup
	stop := make(chan struct{})
	terminal := make(chan struct{})
	go func() {
		defer close(terminal)
		select {
		case <-ctx.Done():
			closePipes()
		case <-stop:
		}
	}()
	defer func() {
		for _, method := range s.config.Methods {
			if method.PeerGone != nil {
				method.PeerGone()
			}
		}
		cancel()
		closePipes()
		workers.Wait()
		close(stop)
		<-terminal
		result = errors.Join(result, outputErr)
	}()
	write := func(response wire.Response) error {
		output.Lock()
		defer output.Unlock()
		if outputErr != nil {
			return outputErr
		}
		if left.Load() {
			return errPeerLeft
		}
		response = boundResponse(response)
		encoded, err := responseJSON(response)
		if err != nil && response.Result != nil {
			response.Result.Status = "unknown"
			response.Result.Code = optional("owner_output_invalid")
			response.Result.Data = nil
			encoded, err = responseJSON(response)
		}
		if err == nil {
			err = ipc.WriteFrame(out, encoded)
		}
		// The write that the peer's end interrupted.
		if err != nil && left.Load() {
			return errPeerLeft
		}
		if err != nil {
			outputErr = fmt.Errorf("response delivery unknown: %w", err)
			cancel()
		}
		return outputErr
	}
	invokeAndWrite := func(call *invocation) error {
		response := s.invoke(ctx, call)
		err := write(response)
		if call.method.AfterReply != nil {
			operation := ""
			if call.request.Params.OperationId != nil {
				operation = *call.request.Params.OperationId
			}
			call.method.AfterReply(envelope.Request{
				RequestID:   call.request.Id,
				OperationID: operation,
				Body:        call.request.Params.Body,
			}, err == nil && response.Result != nil && response.Result.Status == "ok")
		}
		return err
	}
	// beside serves a call beside every other one, or refuses it.
	beside := func(call *invocation) error {
		select {
		case pending <- struct{}{}:
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer func() { <-pending }()
				_ = invokeAndWrite(call)
			}()
			return nil
		default:
			return write(s.result(call.request, &envelope.Outcome{
				Status: "unavailable",
				Code:   "handler_backpressure",
			}))
		}
	}
	receive := func() arrival {
		data, err := ipc.ReadFrame(in)
		if err != nil {
			return arrival{err: err}
		}
		response, call := s.prepareDispatch(data)
		return arrival{
			response: response,
			call:     call,
		}
	}
	if s.servesAhead() {
		// Such a connection is read beside its calls: one that waits for its
		// turn, or runs alone, keeps nothing behind it from the reader.
		read, arrivals := receive, make(chan arrival, readAhead)
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				next := read()
				if next.call != nil && next.call.method.Ahead {
					// A reply that cannot be written ends ctx.
					_ = beside(next.call)
					continue
				}
				select {
				case arrivals <- next:
				case <-ctx.Done():
					return
				}
				if next.err != nil {
					return
				}
			}
		}()
		receive = func() arrival {
			select {
			case next := <-arrivals:
				return next
			case <-ctx.Done():
				return arrival{err: ctx.Err()}
			}
		}
	}
	invalid := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		next := receive()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		response, call, err := next.response, next.call, next.err
		if err == io.EOF {
			left.Store(s.followsPeer())
			return nil
		}
		if err != nil {
			return fmt.Errorf("protocol frame: %w", err)
		}
		// A peer that keeps sending requests refused before any owner runs
		// (malformed frames, refused sequences, stale contexts, unknown
		// methods) is cut off after wire.MaxConsecutiveInvalidRequests. A
		// conforming peer sends none. Any admitted request, including a
		// capacity refusal, resets the count: a valid stream has no limit. A
		// call that is served ahead of the others passes by here and does not.
		if call == nil && response.Error != nil {
			invalid++
		} else {
			invalid = 0
		}
		if call != nil && call.method.Shared {
			// Nothing more is started while every place is taken, so what follows
			// keeps its order.
			select {
			case places <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			shared.Add(1)
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer shared.Done()
				defer func() { <-places }()
				_ = invokeAndWrite(call)
			}()
			continue
		}
		if call != nil && (!call.method.Concurrent || call.request.Params.OperationId != nil) {
			shared.Wait()
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if call != nil {
			serve := invokeAndWrite
			if call.method.Concurrent {
				serve = beside
			}
			if err := serve(call); err != nil {
				return err
			}
			continue
		}
		if err := write(response); err != nil {
			return err
		}
		if invalid >= wire.MaxConsecutiveInvalidRequests {
			return errors.New("consecutive invalid request bound exhausted")
		}
	}
}

// errPeerLeft marks a reply that was not delivered to a peer that had left.
var errPeerLeft = errors.New("response not delivered: the peer left")

func (s *Server) followsPeer() bool {
	for _, method := range s.config.Methods {
		if method.PeerGone != nil {
			return true
		}
	}
	return false
}

func (s *Server) servesAhead() bool {
	for _, method := range s.config.Methods {
		if method.Ahead {
			return true
		}
	}
	return false
}

// Bound owner output before serialization/validation. Raw JSON expansion is
// conservatively counted without building a second, potentially huge response.
func boundResponse(response wire.Response) wire.Response {
	result := response.Result
	if result == nil {
		return response
	}
	unknown := func() wire.Response {
		result.Status = "unknown"
		result.Data = nil
		result.Code = optional("owner_output_bound")
		return response
	}
	if len(result.Status) > 256 || (result.Code != nil && len(*result.Code) > 256) || len(result.Data) > ipc.MaxFrameBytes {
		return unknown()
	}
	if len(result.Data) == 0 {
		return response
	}
	header := response
	metadata := *result
	metadata.Data = nil
	header.Result = &metadata
	encoded, err := json.Marshal(header)
	if err != nil {
		return unknown()
	}
	bound := len(encoded) + 8 + len(result.Data)
	for _, character := range []byte{'<', '>', '&'} {
		bound += 5 * bytes.Count(result.Data, []byte{character})
	}
	bound += 3 * (bytes.Count(result.Data, []byte{0xe2, 0x80, 0xa8}) + bytes.Count(result.Data, []byte{0xe2, 0x80, 0xa9}))
	if bound > ipc.MaxFrameBytes {
		return unknown()
	}
	return response
}

func responseJSON(response wire.Response) ([]byte, error) {
	encoded, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	if err := ipc.ValidateJSON(encoded); err != nil {
		return nil, err
	}
	if err := wire.Validate("Response", encoded); err != nil {
		return nil, err
	}
	return encoded, nil
}
