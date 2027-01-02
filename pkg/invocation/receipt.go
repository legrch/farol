package invocation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

type receipt struct {
	digest  [sha256.Size]byte
	ready   chan struct{}
	outcome *envelope.Outcome
	err     error
}

// Adapters may annotate their copy of an outcome before sending it.
func (r *receipt) answer() (*envelope.Outcome, error) {
	if r.outcome == nil {
		return nil, r.err
	}
	out := *r.outcome
	out.Data = bytes.Clone(out.Data)
	return &out, r.err
}

// Once serves an effect whose operation ID claim spends before the method is
// asked. A spent ID answers unknown unless Replay retained this exact call.
// A duplicate may wait for the first answer but can never perform the effect.
func (c Call[Body, Out]) Once(claim func(string) error, repeated string, failed Failed) Served {
	c.mustFit()
	return func(method rpc.Method) envelope.Method {
		c.mustServe(method)
		var mu sync.Mutex
		receipts := make(map[string]*receipt)
		return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			body, err := c.Admit(request)
			if err != nil || request.OperationID == "" {
				return envelope.InvalidRequest()
			}
			if c.Replay != nil && c.Replay(body) {
				digest := sha256.Sum256(request.Body)
				mu.Lock()
				prior := receipts[request.OperationID]
				if prior != nil && prior.digest == digest {
					mu.Unlock()
					select {
					case <-prior.ready:
						return prior.answer()
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				err = claim(request.OperationID)
				if err == nil {
					r := &receipt{
						digest: digest,
						ready:  make(chan struct{}),
					}
					receipts[request.OperationID] = r
					mu.Unlock()
					defer close(r.ready)
					r.outcome, r.err = c.answer(ctx, method, request.OperationID, body, failed)
					return r.answer()
				}
				mu.Unlock()
			} else {
				err = claim(request.OperationID)
			}
			switch {
			case errors.Is(err, fence.ErrReused):
				return &envelope.Outcome{
					Status: "unknown",
					Code:   repeated,
				}, nil
			case err != nil:
				return envelope.InvalidRequest()
			}
			return c.answer(ctx, method, request.OperationID, body, failed)
		}}
	}
}
