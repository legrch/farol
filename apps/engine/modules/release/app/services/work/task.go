package work

import "context"

// Task is one command for the owner that runs it. The set is closed: only the
// functions below make one, and each knows how its command runs.
type Task struct {
	// online is a task that waits for the network, so Cancel ends it.
	online bool
	// beside is a task that runs beside the others.
	beside bool
	run    func(context.Context, progress) (any, error)
}

// progress is what a task can tell of itself while it runs.
type progress struct {
	received  func(bytes int64)
	verifying func()
}

// owned is one operation of an owner, with the command and the result it has there.
type owned[C, R any] func(context.Context, C) (*R, error)

func (do owned[C, R]) with(command C) func(context.Context, progress) (any, error) {
	return func(ctx context.Context, _ progress) (any, error) { return do.ask(ctx, command) }
}

// ask leaves a failed result out: a nil *R would not be a nil any.
func (do owned[C, R]) ask(ctx context.Context, command C) (any, error) {
	result, err := do(ctx, command)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Find searches for an update.
func Find[C, R any](do owned[C, R], command C) Task {
	return Task{online: true, run: do.with(command)}
}

// Download brings an update in. Its command takes the two calls that tell how far
// it is: the bytes so far, and once that the archive is there.
func Download[C, R any](do owned[C, R], command func(received func(bytes int64), verifying func()) C) Task {
	return Task{online: true, run: func(ctx context.Context, p progress) (any, error) {
		return do.ask(ctx, command(p.received, p.verifying))
	}}
}

// Retain records a downloaded update as ready.
func Retain[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Verify judges a kept archive again.
func Verify[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Discard removes an unpacked package.
func Discard[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Reclaim gives the bytes of a kept archive up.
func Reclaim[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Settle ends what an earlier process left of an update.
func Settle[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Prepare stages a verified package for its installation.
func Prepare[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Launch hands a preparation to the installer helper.
func Launch[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Unprepare gives a preparation up.
func Unprepare[C, R any](do owned[C, R], command C) Task { return Task{run: do.with(command)} }

// Sweep removes one image of an earlier version. It runs beside every other task.
func Sweep[C, R any](do owned[C, R], command C) Task {
	return Task{beside: true, run: do.with(command)}
}
