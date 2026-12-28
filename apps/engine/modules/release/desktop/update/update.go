// Package update is the desktop adapter of the installed updater: the
// release.update.* methods over the one updater service of a core lifetime.
// The desktop opens it with the ports it has, takes the service's effects with
// next, performs them and answers them. Nothing runs before open.
package update

import (
	"context"
	"encoding/json"
	"sync"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// Adapter is the wire of the one updater of a core lifetime.
type Adapter struct {
	lifetime *owner.Lifetime

	// carried holds the next requests whose reply carries an effect. mu guards it.
	mu      sync.Mutex
	carried map[string]struct{}
}

// New builds the adapter. It starts nothing.
func New(lifetime *owner.Lifetime) *Adapter {
	return &Adapter{lifetime: lifetime, carried: map[string]struct{}{}}
}

// Methods exposes the updater, one method for each method of its service. A
// command and next run beside the pipe reader: a command waits for effects that
// the same desktop performs and answers, so it must not hold the reader. A
// request refused there for capacity ran nothing.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"release.update.open":        a.open(),
		"release.update.status":      a.status(),
		"release.update.check":       a.check(),
		"release.update.manual":      a.manual(),
		"release.update.scheduled":   a.scheduled(),
		"release.update.download":    a.download(),
		"release.update.skip":        a.skip(),
		"release.update.later":       a.later(),
		"release.update.prepare":     a.prepare(),
		"release.update.restart":     a.restart(),
		"release.update.confirm":     a.confirm(),
		"release.update.acknowledge": a.acknowledge(),
		"release.update.automatic":   a.automatic(),
		"release.update.onquit":      a.onQuit(),
		"release.update.quit":        a.quit(),
		"release.update.close":       a.close(),
		"release.update.next":        a.next(),
		"release.update.answer":      a.answer(),
		"release.update.progress":    a.progress(),
	}
}

// effect admits a request that may change the state. It carries an operation
// identity, which nothing here deduplicates: a lost answer is never resent.
func effect(r envelope.Request, shape string, value any) bool {
	return r.OperationID != "" && envelope.DecodeBody(r, shape, value) == nil
}

// bound is ctx until the deadline the request names, which lies ahead and no
// further than exchange.MaxWait. The body has passed its closed shape.
func bound(ctx context.Context, r envelope.Request) (context.Context, context.CancelFunc, bool) {
	var body struct {
		DeadlineMillis string `json:"deadlineMillis"`
	}
	if json.Unmarshal(r.Body, &body) != nil {
		return nil, nil, false
	}
	until, err := exchange.Deadline(envelope.Uint(body.DeadlineMillis))
	if err != nil {
		return nil, nil, false
	}
	bounded, cancel := context.WithDeadline(ctx, until)
	return bounded, cancel, true
}

// command is a method that waits for one command of the service. The deadline
// bounds only the wait for the answer: the command goes on, and status tells.
func command[T any](a *Adapter, shape string, run func(context.Context, *owner.Service, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if !effect(r, shape, &body) {
			return envelope.InvalidRequest()
		}
		bounded, cancel, ok := bound(ctx, r)
		if !ok {
			return envelope.InvalidRequest()
		}
		defer cancel()
		service, err := a.lifetime.Opened()
		if err != nil {
			return failed(err)
		}
		return run(bounded, service, body)
	}}
}
