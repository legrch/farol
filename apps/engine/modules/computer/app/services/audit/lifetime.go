package audit

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// ErrStalled answers a call whose work began and has not ended in time. Whether
// it takes effect is not known.
var ErrStalled = failure.New(failure.Unknown, "OPERATION_LOG_STALLED")

// errBusy answers a call that was not begun, as a full pipe does: a writer keeps
// what it sent and asks again.
var errBusy = failure.New(failure.Unavailable, "handler_backpressure")

const (
	// callBound is how long a log call may take before its answer is given up. A
	// pipe's client ends the whole pipe over a request it waits longer for.
	callBound = 10 * time.Second
	// stopBound is how long a closing backend waits for the background turn.
	stopBound = 2 * time.Second
	// rowBound is how long an owner in this engine waits for one of its rows: the
	// tunnel is started and stopped whatever the disk does.
	rowBound = 500 * time.Millisecond
	// drainBound is how long the closing flush waits for it: the writer's own
	// wait for the answer is as short.
	drainBound = 500 * time.Millisecond
	// stoppedBound is how long a closing backend waits to record the end of its
	// own stop. The desktop ends a core one second after closing its pipe.
	stoppedBound = 300 * time.Millisecond
	// joinBound is how long a closing backend waits for the calls' work before
	// the owners it uses are released, within the same second.
	joinBound = 500 * time.Millisecond
)

// LifetimeDependencies are the log, the timers that bound every wait for it, and
// the gate of the count of its calls. That gate is not the log's: a write that is
// stuck holds the log's.
type LifetimeDependencies struct {
	Log    *Service
	Timers client.Timers
	Gate   Gate
}

// Lifetime is the log as one running backend serves it: the background work that
// reads how started processes ended, and the bound of every call. No caller waits
// for the log longer than that, and while the work of one call is late no other is
// begun. A closing backend ends the background work first and then flushes.
type Lifetime struct {
	LifetimeDependencies

	runner *runner
	calls  *calls
}

// Open starts the background work, which ends with ctx or with the lifetime. A
// launch with no log has no work to start, and its calls are refused.
func Open(ctx context.Context, d LifetimeDependencies) *Lifetime {
	l := &Lifetime{LifetimeDependencies: d, calls: &calls{gate: d.Gate, timers: d.Timers}}
	if d.Log.Repository != nil {
		// A turn that fails changes nothing and the next one starts afresh.
		l.runner = run(ctx, d.Timers, func(ctx context.Context) {
			d.Log.lost(l.calls.owed())
			_, _ = d.Log.Observe(ctx, ObserveCommand{})
		})
	}
	return l
}

// Append is that of the log. The work of a call that writes does not end with
// its caller, and goes on past an answer that was given up.
func (l *Lifetime) Append(ctx context.Context, command AppendCommand) (*AppendResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, givenUp func() bool) (*AppendResult, error) {
		return l.Log.writerFor(givenUp).Append(ctx, command)
	})
}

// record writes one row of the engine's own, for a caller that waits until ctx
// ends and goes on whatever became of it. The work goes on past that, and ended
// says when it is over. A row that has no turn is lost and counted; none is
// written twice. A closed log still takes it.
func (l *Lifetime) record(ctx context.Context, row Item, ended func()) {
	_, err := begin(ctx, context.WithoutCancel(ctx), l.calls, true, func(ctx context.Context, _ func() bool) (*AppendResult, error) {
		defer ended()
		return l.Log.Append(ctx, AppendCommand{Items: []Item{row}})
	})
	if errors.Is(err, errBusy) {
		ended()
		l.calls.lose(row)
	}
}

// rows writes the rows of one owner in this engine, in their order. The owner waits
// for each only shortly, whatever the disk does.
type rows struct {
	log *Lifetime
	now func() time.Time
	// turn is filled while a row is being written.
	turn chan struct{}
}

func newRows(log *Lifetime, now func() time.Time) rows {
	return rows{log: log, now: now, turn: make(chan struct{}, 1)}
}

// write appends one row. It is written whatever became of ctx.
func (r rows) write(ctx context.Context, source, kind, outcome, code string, took time.Duration, lifecycle *audit.Lifecycle) {
	milliseconds := max(took.Round(time.Millisecond).Milliseconds(), 0)
	event := audit.Event{At: r.now().UnixMilli(), DurationMs: milliseconds, Source: source, Kind: kind,
		Stated: audit.Statement{Outcome: outcome}, Lifecycle: lifecycle}
	if code != "" {
		event.Stated.Code = &code
	}
	row := Item{Event: audit.Marshal(event)}
	ctx, cancel := within(context.WithoutCancel(ctx), r.log.Timers, rowBound)
	defer cancel()
	select {
	case r.turn <- struct{}{}:
		r.log.record(ctx, row, func() { <-r.turn })
	case <-ctx.Done():
		r.log.calls.lose(row)
	}
}

// Label is that of the log.
func (l *Lifetime) Label(ctx context.Context, command LabelCommand) (*LabelResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*LabelResult, error) { return l.Log.Label(ctx, command) })
}

// Notice is that of the log.
func (l *Lifetime) Notice(ctx context.Context, command NoticeCommand) (*NoticeResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*NoticeResult, error) { return l.Log.Notice(ctx, command) })
}

// Flush is that of the log. The background work goes on.
func (l *Lifetime) Flush(ctx context.Context, command FlushCommand) (*FlushResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*FlushResult, error) { return l.Log.Flush(ctx, command) })
}

// Snapshot is that of the log. The work of a call that only reads ends with its
// answer.
func (l *Lifetime) Snapshot(ctx context.Context, query SnapshotQuery) (*SnapshotResult, error) {
	return reading(ctx, l.calls, func(ctx context.Context) (*SnapshotResult, error) { return l.Log.Snapshot(ctx, query) })
}

// Reader looks up diagnostics under one caller's current path authority.
type Reader interface {
	Lookup(context.Context, LookupQuery) (*LookupResult, error)
}

type diagnosticReader struct {
	lifetime  *Lifetime
	authorize func(context.Context) string
}

// For binds the path check to one read. An empty binding grants nothing.
func (l *Lifetime) For(authorize func(context.Context) string) Reader {
	return diagnosticReader{lifetime: l, authorize: authorize}
}

// Lookup asks nobody for authority once nobody waits.
func (d diagnosticReader) Lookup(ctx context.Context, query LookupQuery) (*LookupResult, error) {
	l := d.lifetime
	return reading(ctx, l.calls, func(ctx context.Context) (*LookupResult, error) { return l.Log.lookup(ctx, query, d.authorize) })
}

// DrainResult reports whether the counters were stored, and whether the
// background work ended in time.
type DrainResult struct{ Saved, Drained bool }

// Drain is the flush of a closing backend. The background work ends first, so
// that what it appends is on disk before the answer, and then the record of the
// core's own stop begins.
func (l *Lifetime) Drain(ctx context.Context, command FlushCommand) (*DrainResult, error) {
	drained := l.end(ctx, drainBound)
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*DrainResult, error) {
		// A start that is not written is already counted and never holds the
		// flush back.
		l.Log.lost(l.calls.owed())
		_, _ = l.Log.Stop(ctx, StopCommand{})
		flushed, err := l.Log.Flush(ctx, command)
		if err != nil {
			return nil, err
		}
		return &DrainResult{Saved: flushed.Saved, Drained: drained}, nil
	})
}

// Close ends the background work of a closing backend and joins the calls'.
// After it no call begins.
func (l *Lifetime) Close() {
	l.end(context.Background(), stopBound)
	ctx, cancel := within(context.Background(), l.Timers, joinBound)
	defer cancel()
	l.calls.join(ctx)
}

// Stopped records the end of the stop that Drain began, after the other owners
// closed; confirmed is that all of them did. A closed log still takes it, and one
// that is stalled keeps only the start.
func (l *Lifetime) Stopped(confirmed bool) {
	ctx, cancel := within(context.Background(), l.Timers, stoppedBound)
	defer cancel()
	_, _ = begin(ctx, context.Background(), l.calls, true, func(ctx context.Context, _ func() bool) (*StoppedResult, error) {
		l.Log.lost(l.calls.owed())
		return l.Log.Stopped(ctx, StoppedCommand{Confirmed: confirmed})
	})
}

// end ends the background work, reporting whether it ended within bound.
func (l *Lifetime) end(ctx context.Context, bound time.Duration) bool {
	ctx, cancel := within(ctx, l.Timers, bound)
	defer cancel()
	return l.runner.stop(ctx)
}

// within is ctx that also ends once bound has passed.
func within(ctx context.Context, timers client.Timers, bound time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	due, stop := timers.Timer(bound)
	go func() {
		defer stop()
		select {
		case <-due:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
