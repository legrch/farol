package exchange

import (
	"context"
	"errors"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/pkg/exchange"
)

// Exchange hands command out at most once and waits for its answer. An error that
// is client.ErrNotHandedOut proves that no poll was given the command; after any
// other error it may have run.
func (b *Client) Exchange(ctx context.Context, command browser.Command) (browser.Reply, error) {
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
		err = clientport.ErrPageGone
	}
	if call.Withdraw() {
		return nil, unsent{err}
	}
	return nil, err
}

// awaitPeer reports whether the call is to be waited for: a desktop has polled,
// or the call ended first. It is false once the window passed without a poll.
func (b *Client) awaitPeer(call *exchange.Call[browser.Reply]) bool {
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
func (b *Client) submit(ctx context.Context, command browser.Command) (*exchange.Call[browser.Reply], error) {
	if ctx == nil || ctx.Err() != nil || b.ctx.Err() != nil {
		return nil, errExchangeUnavailable
	}
	lease, deadline, ok := bounds(command)
	if !ok || lease.Identity.ProfileID != b.config.ProfileID || lease.BackendGeneration != b.config.BackendGeneration {
		return nil, errExchangeIdentity
	}
	kind, body, err := encode(command)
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
		return nil, clientport.ErrPageGone
	}
	call, err := b.queue.Submit(ctx, until, exchange.Command{
		ID:   id,
		Kind: kind,
		Body: body,
	})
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
