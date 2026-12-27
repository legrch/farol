// Package browser is the Chat desktop adapter of the browser capability: the
// reciprocal exchange over the inherited host pipe, its wire mapping and the
// methods the desktop polls and answers.
package browser

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

var (
	errExchangeInvalid      = errors.New("browser_exchange_invalid")
	errExchangeNotQuiescent = errors.New("browser_exchange_not_quiescent")
	errExchangeUnavailable  = errors.New("browser_exchange_unavailable")
	errExchangeIdentity     = errors.New("browser_exchange_identity")
	errExchangeQuiesced     = errors.New("browser_exchange_quiesced")
	errExchangeSaturated    = errors.New("browser_exchange_saturated")
	errReplyKindMismatch    = errors.New("browser_reply_kind_mismatch")
	errReplyNotCurrent      = errors.New("browser_reply_not_current")
)

// liveCalls bounds the reciprocal calls one exchange retains.
const liveCalls = 8

// attachWindow is how long a command waits for the first poll of this lifetime.
// The desktop writes its first poll to the pipe ahead of its first chat command,
// so only the order in which the engine takes up the two can differ. The
// command's own deadline bounds the wait as well.
const attachWindow = 2 * time.Second

// unsent is the reason a command was never handed out, which proves that it had
// no effect.
type unsent struct{ error }

func (e unsent) Unwrap() error      { return e.error }
func (unsent) Is(target error) bool { return target == client.ErrNotHandedOut }

// Exchange is transport correlation for one inherited host pipe, not a
// scheduler or turn owner. It retains at most eight one-shot reciprocal calls.
// Memory is bounded by those live calls only: a settled call leaves the queue
// and its random command ID is never reissued, so a late or repeated reply is
// refused without a lifetime history. Chat owns all admission, intent, queue,
// result and retry policy.
type Exchange struct {
	ctx   context.Context
	peer  wire.Context
	queue *exchange.Queue[bridge.Reply]
	// pipe bounds the queue: it ends with ctx, or ahead of it with the pipe to
	// the desktop.
	pipe context.Context
	end  context.CancelFunc
	// attached is closed by the first poll: until then no desktop drives a page.
	attached chan struct{}
	attach   sync.Once
}

var _ client.Exchange = (*Exchange)(nil)

func New(ctx context.Context, peer wire.Context) (*Exchange, error) {
	if ctx == nil || ctx.Err() != nil || !envelope.ValidID(peer.ProfileId) || !envelope.ValidID(peer.BackendGeneration) {
		return nil, errExchangeInvalid
	}
	pipe, end := context.WithCancel(ctx)
	queue, err := exchange.New[bridge.Reply](pipe, liveCalls)
	if err != nil {
		end()
		return nil, errExchangeInvalid
	}
	return &Exchange{ctx: ctx, peer: peer, queue: queue, pipe: pipe, end: end, attached: make(chan struct{})}, nil
}

// Disconnect is the end of the pipe to the desktop. Every wait for the page ends
// now, not at its deadline, and no later command is queued. It settles nothing:
// each owner treats the call as one that was not answered. It cannot be
// reversed.
func (b *Exchange) Disconnect() { b.end() }

// gone reports that the pipe ended while the runtime goes on.
func (b *Exchange) gone() bool { return b.pipe.Err() != nil && b.ctx.Err() == nil }

// QuiescePolling is transport shutdown after the actual Chat owner retires.
// It wakes an idle reciprocal poll without closing the pipe needed for the
// retirement ACK. Outstanding effects must settle first; this supplies no
// provider cleanup or retirement proof and cannot be reversed.
func (b *Exchange) QuiescePolling() error {
	if b.queue.Quiesce() != nil {
		return errExchangeNotQuiescent
	}
	return nil
}

// State observes the underlying queue. It grants no custody of any call.
func (b *Exchange) State() exchange.State { return b.queue.State() }

// Exchange hands command out at most once and waits for its answer. An error that
// is client.ErrNotHandedOut proves that no poll was given the command; after any
// other error it may have run.
func (b *Exchange) Exchange(ctx context.Context, command bridge.Command) (bridge.Reply, error) {
	call, err := b.submit(ctx, command)
	if err != nil {
		return nil, unsent{err}
	}
	defer call.Release()
	if !b.awaitPeer(call) && call.Withdraw() {
		return nil, unsent{errExchangeUnavailable}
	}
	reply, err := call.Wait()
	if err == nil {
		return reply, nil
	}
	// A deadline, or an answer that was read and refused, keeps its own error.
	if errors.Is(err, context.Canceled) && b.gone() {
		err = client.ErrPageGone
	}
	if call.Withdraw() {
		return nil, unsent{err}
	}
	return nil, err
}

// awaitPeer reports whether the call is to be waited for: a desktop has polled,
// or the call ended first. It is false once the window passed without a poll.
func (b *Exchange) awaitPeer(call *exchange.Call[bridge.Reply]) bool {
	window := time.NewTimer(attachWindow)
	defer window.Stop()
	select {
	case <-b.attached:
	case <-call.Done():
	case <-b.pipe.Done():
	case <-window.C:
		return false
	}
	return true
}

// submit queues command. Its every error precedes the queue.
func (b *Exchange) submit(ctx context.Context, command bridge.Command) (*exchange.Call[bridge.Reply], error) {
	if ctx == nil || ctx.Err() != nil || b.ctx.Err() != nil {
		return nil, errExchangeUnavailable
	}
	lease, ok := commandLease(command)
	if !ok || lease.Identity.ProfileID != b.peer.ProfileId || lease.BackendGeneration != b.peer.BackendGeneration {
		return nil, errExchangeIdentity
	}
	kind, body, deadline, err := encodeCommand(command)
	if err != nil {
		return nil, err
	}
	until, err := Deadline(deadline)
	if err != nil {
		return nil, err
	}
	if b.gone() {
		return nil, client.ErrPageGone
	}
	id, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	call, err := b.queue.Submit(ctx, until, exchange.Command{ID: id, Kind: kind, Body: body})
	if err != nil {
		return nil, submitError(err)
	}
	return call, nil
}

func submitError(err error) error {
	if errors.Is(err, exchange.ErrQuiesced) {
		return errExchangeQuiesced
	}
	if errors.Is(err, exchange.ErrSaturated) {
		return errExchangeSaturated
	}
	return errExchangeUnavailable
}

func (b *Exchange) next(ctx context.Context, deadline uint64) (*wire.BrowserCommand, error) {
	until, err := Deadline(deadline)
	if err != nil {
		return nil, err
	}
	b.attach.Do(func() { close(b.attached) })
	command, err := b.queue.Next(ctx, until)
	if err != nil || command == nil {
		return nil, err
	}
	return &wire.BrowserCommand{CommandId: command.ID, Kind: command.Kind, Body: command.Body}, nil
}

func (b *Exchange) complete(reply wire.BrowserReply) error {
	// The queue consumes the call before this parses. A malformed or crossed
	// reply cannot be corrected by another Send, another completion or a later
	// request with the same call ID.
	err := b.queue.Complete(reply.CommandId, func(sent exchange.Command) (bridge.Reply, error) {
		if reply.Kind != sent.Kind {
			return nil, errReplyKindMismatch
		}
		return decodeReply(reply.Kind, reply.Body)
	})
	if errors.Is(err, exchange.ErrNotCurrent) {
		return errReplyNotCurrent
	}
	return err
}

// discard spends the delivered command an unreadable reply names, so that no
// later reply can answer it. It reports whether there was such a command.
func (b *Exchange) discard(id string) bool {
	err := b.queue.Complete(id, func(exchange.Command) (bridge.Reply, error) {
		return nil, errReplyInvalid
	})
	return !errors.Is(err, exchange.ErrNotCurrent)
}
