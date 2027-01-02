// Package versions is the inbound job that removes the old versions of Farol
// once the engine has run for a while.
package versions

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/versions"
)

// wait is how long the engine runs before the old versions are removed.
const wait = 2 * time.Minute

// remover removes the old versions that a profile keeps.
type remover interface {
	RemoveOld(context.Context) error
}

// Job removes the old versions once.
type Job struct {
	remover remover
	timers  clientport.Timers
}

// New returns the job over remover.
func New(remover remover, timers clientport.Timers) *Job {
	return &Job{
		remover: remover,
		timers:  timers,
	}
}

// Run waits, then removes the old versions. It ends at once with ctx.
func (j *Job) Run(ctx context.Context) error {
	due, stop := j.timers.Timer(wait)
	defer stop()
	select {
	case <-ctx.Done():
	case <-due:
	}
	// The timer and the end of ctx may have become ready together.
	if err := ctx.Err(); err != nil {
		return err
	}
	return j.remover.RemoveOld(ctx)
}

// Running is a job on a goroutine of its own.
type Running struct {
	ended   chan struct{}
	failure error
}

// Start runs under ctx the job of the launch on the operating system goos with
// this home and state directory.
// compose builds it over the profile folder. A launch whose profile keeps its
// old versions has no job, and the answer is nil.
func Start(ctx context.Context, goos, home, state string, compose func(profile string) *Job) *Running {
	profile, ok := versions.Place(goos, home, state)
	if !ok {
		return nil
	}
	job := compose(profile)
	running := &Running{ended: make(chan struct{})}
	go func() {
		defer close(running.ended)
		running.failure = job.Run(ctx)
	}()
	return running
}

// Join waits until the run is over and returns what it ended with.
func (r *Running) Join() error {
	<-r.ended
	return r.failure
}
