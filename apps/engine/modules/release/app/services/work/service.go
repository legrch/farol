// Package work runs what the owner of deliveries (app/services/delivery) and the
// sweeper (app/services/sweep) do. A piece of work can last longer than a request
// may, so Begin starts one, Wait follows it to its end, and Cancel gives up what is
// still on the network.
package work

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

const (
	// closeBound is how long the core's close, or an update, waits for work that was
	// stopped.
	closeBound = 5 * time.Second
	// progressEvery is how often a wait ends only to tell how much has arrived.
	progressEvery = 250 * time.Millisecond
)

var (
	// ErrBusy refuses a work while another runs or once none may begin, and the end
	// of a sweep that still runs.
	ErrBusy = errors.New("update_delivery_busy")
	// ErrUnavailable refuses a work that could not be named.
	ErrUnavailable = errors.New("update_delivery_unavailable")
	// ErrOtherWork refuses a wait for a work that is not the last of its line.
	ErrOtherWork = errors.New("update_delivery_other_work")
	// ErrStillWorking is a close that did not see its work end.
	ErrStillWorking = errors.New("update_delivery_still_working")

	errNoTask = errors.New("update_delivery_no_task")
)

// Dependencies are what the service runs with. Gate is its own, and NewID names
// each work.
type Dependencies struct {
	Gate   release.StateGate
	Timers client.UpdateTimers
	NewID  func() (string, error)
}

// Service runs one piece of work at a time, and beside it one sweep: images are
// removed behind the window, where nothing the owner asks for waits for them. The
// last one keeps its outcome until the next begins, so a wait whose answer was lost
// can ask again.
type Service struct {
	Dependencies
	every time.Duration
	bound time.Duration

	// What is below is guarded by Gate.
	last, aside *work
	// cancelled refuses every further search and download, swept every sweep, shut
	// every work.
	cancelled, swept, shut bool
}

// New builds the service. It starts nothing.
func New(dependencies Dependencies) *Service {
	return &Service{Dependencies: dependencies, every: progressEvery, bound: closeBound}
}

// work is one piece of work. All but its first line is guarded by Service.Gate.
type work struct {
	id     string
	online bool
	stop   context.CancelFunc
	// changed is closed and replaced when the stage changes, done once it ended.
	changed, done chan struct{}

	stage          Stage
	received       int64
	told           Stage
	toldReceived   int64
	result         any
	failure        *delivery.Failure
	over, verified bool
}

// step tells who waits that the work moved on. The caller holds the gate.
func (w *work) step() {
	close(w.changed)
	w.changed = make(chan struct{})
}
