// Package provider owns per-dispatch callback serialization, not provider
// selection, task admission, transport, retry or shared lifecycle state.
package provider

import (
	"context"
	"sync"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type progress struct {
	mu      sync.Mutex
	record  func(context.Context, task.Reference) error
	closed  bool
	failure error
}

var _ clientport.ProgressFactory = NewProgress
var _ clientport.Progress = (*progress)(nil)

func NewProgress(record func(context.Context, task.Reference) error) clientport.Progress {
	return &progress{record: record}
}

func (p *progress) Record(ctx context.Context, ref task.Reference) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return domain.ErrUnknown
	}
	if p.failure != nil {
		return p.failure
	}
	if p.record == nil {
		p.failure = domain.ErrUnavailable
	} else if err := ctx.Err(); err != nil {
		p.failure = err
	} else {
		p.failure = p.record(ctx, ref)
	}
	return p.failure
}

func (p *progress) Close(inspect func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return domain.ErrUnknown
	}
	p.closed = true
	if p.failure != nil {
		return p.failure
	}
	if p.record == nil || inspect == nil {
		return domain.ErrUnavailable
	}
	return inspect()
}
