// Package delivery is the desktop adapter of the owner that brings updates in, and
// of the one that removes the images they leave: the release.delivery.* methods.
// The work can last longer than a request may, so begin starts one piece of it,
// wait follows that piece to its end, and cancel gives up what is still on the
// network.
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/pkg/envelope"
)

const (
	// closeBound is how long the core's close, or an update, waits for work that was
	// stopped.
	closeBound = 5 * time.Second
	// progressEvery is how often a wait ends only to tell how much has arrived.
	progressEvery = 250 * time.Millisecond

	transferring = "transferring"
	verifying    = "verifying"
)

var errStillWorking = errors.New("update_delivery_still_working")

// Adapter runs one piece of work at a time, and beside it one sweep: images are
// removed behind the window, where nothing the owner asks for waits for them. The
// last one keeps its outcome until the next begins, so a wait whose answer was lost
// can ask again.
type Adapter struct {
	service *owner.Service
	sweeper *sweep.Service
	every   time.Duration
	bound   time.Duration

	// mu guards what is below it.
	mu          sync.Mutex
	last, aside *work
	// cancelled refuses every further search and download, swept every sweep, shut
	// every work.
	cancelled, swept, shut bool
}

// New builds the adapter. It starts nothing.
func New(service *owner.Service, sweeper *sweep.Service) *Adapter {
	return &Adapter{service: service, sweeper: sweeper, every: progressEvery, bound: closeBound}
}

// Methods exposes the owner. cancel may wait, and one that overtakes a begin refuses
// what that would have begun.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"release.delivery.begin":  {Handle: a.begin},
		"release.delivery.wait":   {Concurrent: true, Handle: a.wait},
		"release.delivery.cancel": {Concurrent: true, Handle: a.cancel},
	}
}

// work is one piece of work. All but its first line is guarded by Adapter.mu.
type work struct {
	id     string
	online bool
	stop   context.CancelFunc
	// changed is closed and replaced when the stage changes, done once it ended.
	changed, done chan struct{}

	stage          string
	received       int64
	told           string
	toldReceived   int64
	result         json.RawMessage
	failure        *delivery.Failure
	over, verified bool
}

// step tells who waits that the work moved on. The caller holds mu.
func (w *work) step() {
	close(w.changed)
	w.changed = make(chan struct{})
}

// Shutdown stops the work and waits for it, at most closeBound. What it leaves
// on disk is judged at the next start, as after a crash.
func (a *Adapter) Shutdown() error {
	a.mu.Lock()
	a.shut = true
	works := []*work{a.last, a.aside}
	a.mu.Unlock()
	for _, one := range works {
		if one != nil {
			one.stop()
		}
	}
	late := time.After(a.bound)
	for _, one := range works {
		if one == nil {
			continue
		}
		select {
		case <-one.done:
		case <-late:
			return errStillWorking
		}
	}
	return nil
}
