// Package exchange keeps the commands to the page until the desktop asks for them,
// and brings each reply back to the call that waits for it. It spells each command
// as the JSON the page reads and reads the replies.
package exchange

import (
	"context"
	"errors"
	"sync"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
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
type unsent struct {
	error
}

func (e unsent) Unwrap() error { return e.error }

func (unsent) Is(target error) bool {
	return target == clientport.ErrNotHandedOut
}

// Config is one backend's exchange as composition builds it.
type Config struct {
	// The one backend whose commands are taken.
	ProfileID         string
	BackendGeneration string
	// ValidID reports whether the page's wire can name a backend so.
	ValidID func(string) bool
	// NewID names one command. It never gives an ID twice.
	NewID func() (string, error)
}

func (c Config) valid() bool {
	return c.ValidID != nil && c.ValidID(c.ProfileID) && c.ValidID(c.BackendGeneration) && c.NewID != nil
}

// Client is transport correlation for one inherited host pipe, not a
// scheduler or turn owner. It retains at most eight one-shot reciprocal calls.
// Memory is bounded by those live calls only: a settled call leaves the queue
// and its random command ID is never reissued, so a late or repeated reply is
// refused without a lifetime history. Chat owns all admission, intent, queue,
// result and retry policy.
type Client struct {
	ctx    context.Context
	config Config
	queue  *exchange.Queue[browser.Reply]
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
	_ clientport.Exchange = (*Client)(nil)
	_ clientport.Mailbox  = (*Client)(nil)
)

// New returns the exchange of one backend, which lives as long as ctx.
func New(ctx context.Context, config Config) (*Client, error) {
	if ctx == nil || ctx.Err() != nil || !config.valid() {
		return nil, errExchangeInvalid
	}
	pipe, end := context.WithCancel(ctx)
	queue, err := exchange.New[browser.Reply](pipe, liveCalls)
	if err != nil {
		end()
		return nil, errExchangeInvalid
	}
	return &Client{
		ctx:      ctx,
		config:   config,
		queue:    queue,
		pipe:     pipe,
		end:      end,
		attached: make(chan struct{}),
	}, nil
}

// State observes the underlying queue. It grants no custody of any call.
func (b *Client) State() exchange.State {
	return b.queue.State()
}

// gone reports that the pipe ended while the runtime goes on.
func (b *Client) gone() bool {
	return b.pipe.Err() != nil && b.ctx.Err() == nil
}
