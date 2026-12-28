// Package exchange keeps the commands to the page until the desktop asks for them,
// and brings each reply back to the call that waits for it. It knows the values of
// the bridge and no wire: its codec spells them.
package exchange

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/pkg/exchange"
)

var (
	errExchangeInvalid      = errors.New("browser_exchange_invalid")
	errExchangeNotQuiescent = errors.New("browser_exchange_not_quiescent")
	errExchangeUnavailable  = errors.New("browser_exchange_unavailable")
	errExchangeIdentity     = errors.New("browser_exchange_identity")
	errExchangeQuiesced     = errors.New("browser_exchange_quiesced")
	errExchangeSaturated    = errors.New("browser_exchange_saturated")
	errReplyInvalid         = errors.New("browser_reply_invalid")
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

// Config is one backend's exchange as composition builds it.
type Config struct {
	// The one backend whose commands are taken.
	ProfileID, BackendGeneration string
	// ValidID reports whether the page's wire can name a backend so.
	ValidID func(string) bool
	// Encode spells a command as the page reads it, or refuses it. It runs before
	// the command is queued.
	Encode func(bridge.Command) (kind string, body []byte, err error)
	// Decode reads the reply to a command of kind, or refuses it. It runs after
	// that command is spent.
	Decode func(kind string, body []byte) (bridge.Reply, error)
	// NewID names one command. It never gives an ID twice.
	NewID func() (string, error)
}

func (c Config) valid() bool {
	return c.ValidID != nil && c.ValidID(c.ProfileID) && c.ValidID(c.BackendGeneration) && c.Encode != nil && c.Decode != nil && c.NewID != nil
}

// Exchange is transport correlation for one inherited host pipe, not a
// scheduler or turn owner. It retains at most eight one-shot reciprocal calls.
// Memory is bounded by those live calls only: a settled call leaves the queue
// and its random command ID is never reissued, so a late or repeated reply is
// refused without a lifetime history. Chat owns all admission, intent, queue,
// result and retry policy.
type Exchange struct {
	ctx    context.Context
	config Config
	queue  *exchange.Queue[bridge.Reply]
	// pipe bounds the queue: it ends with ctx, or ahead of it with the pipe to
	// the desktop.
	pipe context.Context
	end  context.CancelFunc
	// ending puts the end of the pipe before or after the queueing of a command,
	// never into it.
	ending sync.Mutex
	// attached is closed by the first poll: until then no desktop drives a page.
	attached chan struct{}
	attach   sync.Once
}

var (
	_ client.Exchange = (*Exchange)(nil)
	_ client.Mailbox  = (*Exchange)(nil)
)

// New returns the exchange of one backend, which lives as long as ctx.
func New(ctx context.Context, config Config) (*Exchange, error) {
	if ctx == nil || ctx.Err() != nil || !config.valid() {
		return nil, errExchangeInvalid
	}
	pipe, end := context.WithCancel(ctx)
	queue, err := exchange.New[bridge.Reply](pipe, liveCalls)
	if err != nil {
		end()
		return nil, errExchangeInvalid
	}
	return &Exchange{ctx: ctx, config: config, queue: queue, pipe: pipe, end: end, attached: make(chan struct{})}, nil
}

// Disconnect is the end of the pipe to the desktop. Every wait for the page ends
// now, not at its deadline, and no later command is queued. It settles nothing:
// each owner treats the call as one that was not answered. It cannot be
// reversed.
func (b *Exchange) Disconnect() {
	b.ending.Lock()
	defer b.ending.Unlock()
	b.end()
}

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
	lease, deadline, ok := bounds(command)
	if !ok || lease.Identity.ProfileID != b.config.ProfileID || lease.BackendGeneration != b.config.BackendGeneration {
		return nil, errExchangeIdentity
	}
	kind, body, err := b.config.Encode(command)
	if err != nil {
		return nil, err
	}
	until, err := instant(deadline)
	if err != nil {
		return nil, err
	}
	id, err := b.config.NewID()
	if err != nil {
		return nil, err
	}
	b.ending.Lock()
	defer b.ending.Unlock()
	if b.gone() {
		return nil, client.ErrPageGone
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

// Next hands out the oldest command that still can run, once. The first call says
// that a desktop drives the page.
func (b *Exchange) Next(ctx context.Context, deadlineMillis uint64) (*client.Handout, error) {
	until, err := instant(deadlineMillis)
	if err != nil {
		return nil, err
	}
	b.attach.Do(func() { close(b.attached) })
	command, err := b.queue.Next(ctx, until)
	if err != nil || command == nil {
		return nil, err
	}
	return &client.Handout{ID: command.ID, Kind: command.Kind, Body: command.Body}, nil
}

// Complete brings the reply to a command. The queue consumes the call before this
// reads the reply: a malformed or crossed one cannot be corrected by another Send,
// another completion or a later request with the same call ID.
func (b *Exchange) Complete(id, kind string, body []byte) error {
	err := b.queue.Complete(id, func(sent exchange.Command) (bridge.Reply, error) {
		if kind != sent.Kind {
			return nil, errReplyKindMismatch
		}
		reply, err := b.config.Decode(kind, body)
		// Only the exchange proves that a command was not handed out, and this one was.
		if errors.Is(err, client.ErrNotHandedOut) {
			return nil, errReplyInvalid
		}
		return reply, err
	})
	if errors.Is(err, exchange.ErrNotCurrent) {
		return errReplyNotCurrent
	}
	return err
}

// Discard spends the delivered command an unreadable reply names, so that no
// later reply can answer it. It reports whether there was such a command.
func (b *Exchange) Discard(id string) bool {
	err := b.queue.Complete(id, func(exchange.Command) (bridge.Reply, error) {
		return nil, errReplyInvalid
	})
	return !errors.Is(err, exchange.ErrNotCurrent)
}
