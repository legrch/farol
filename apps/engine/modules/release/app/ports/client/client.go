package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// Desktop starts the packaged desktop and waits for its exit.
type Desktop interface {
	Run(asked func()) update.Ended
	Tell(update.Status)
}

// Updater holds a staged update until one final decision.
type Updater interface {
	Place() update.Place
	Check(ctx context.Context, offered func(update.Release) bool) (staged bool, err error)
	Install(ctx context.Context, reopen bool) error
	Discard()
}

// Timers starts a timer and returns its channel and stop operation.
type Timers interface {
	Timer(time.Duration) (<-chan time.Time, func() bool)
}
