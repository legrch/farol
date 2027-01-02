// Package audit is the one owner of the operations log in a running backend:
// it takes what the writers record, answers what is retained, and appends the
// end of the processes it observes. An entry whose write is not confirmed is
// reported unknown and never written again.
package audit

import (
	"context"
	"time"

	clockport "github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// errUnavailable refuses every call of a launch that has no state directory:
// nothing was read or written.
var errUnavailable = failure.New(failure.Refused, "OPERATION_LOG_UNAVAILABLE")

// Deps are the capability's ports. Repository is nil where this launch
// has no operations directory, and Ends nil where no process can be observed.
type Deps struct {
	Repository repoport.Audit
	Ends       peerport.ProcessEnds
	Clock      clockport.Clock
	Limits     audit.Limits
	Generation string
	// Gate orders the service's work on one log.
	Gate gate.Gate
	// Interrupted names each command that never settled by a key of its own, which
	// every launch gives it again, and tells when it began.
	Interrupted repoport.InterruptedWrites
}

var _ capabilityport.AuditLog = (*Capability)(nil)

// Capability owns the log of one backend lifetime.
type Capability struct {
	Deps

	// Guarded by Gate. labels is nil until the owner's workspaces are told.
	labels []audit.Label
	told   bool
	own    audit.Counters
	// unsaved says that own holds counts the disk has not taken. They stay owed
	// until a save succeeds.
	unsaved bool
	pruned  time.Time
	held    []audit.Held
	// reads counts the revisions this backend has named.
	reads    int
	unknown  map[audit.Process]bool
	observer *audit.Observer
	// stopping is the start of the core's own stop, stopped that its end was
	// written.
	stopping *audit.Entry
	stopped  bool
	// executions are the entries of the last trusted read that name one, which
	// is all the observer judges, and known while nothing was written since.
	// Every entry of this launch is written here, so the background turns of an
	// engine nobody uses read no file.
	executions []audit.Entry
	known      bool
}

// New composes the capability; it touches nothing until it is called.
func New(d Deps) *Capability {
	return &Capability{
		Deps:     d,
		unknown:  map[audit.Process]bool{},
		observer: audit.NewObserver(d.Generation),
	}
}

func (c *Capability) open() error {
	if c == nil || c.Repository == nil {
		return errUnavailable
	}
	return nil
}

// ready is a context that may still start work.
func ready(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return errUnavailable
	}
	return nil
}

// forget ends what the held reads say of the log as it is now. Their pages
// stay: they are of the read, not of the log.
func (c *Capability) forget() {
	for n := range c.held {
		c.held[n].Mark = ""
	}
}

// current is the owner index as last told, else as stored.
func (c *Capability) current() []audit.Label {
	if c.told {
		return c.labels
	}
	return c.Repository.ListLabels()
}

// read is the retained log under labels: the settled entries and what nobody
// could record, the named writers' own counters excepted.
func (c *Capability) read(labels []audit.Label, exclude ...string) audit.Read {
	read := c.Repository.ReadEntries(repoport.ReadEntriesParams{
		Labels:  labels,
		Exclude: append(exclude, c.Repository.WriterName()),
	})
	read.Entries = audit.Settle(read.Entries, c.Limits.Entries)
	read.Counters.Add(c.own)
	return read
}

// publish stores the log's own counters where they are owed, and reports that
// none are. Every later turn of the log's work asks again, so that a loss the
// disk would not take for a moment is still there after a restart.
func (c *Capability) publish() bool {
	if c.unsaved && c.Repository.SaveCounters(repoport.SaveCountersParams{
		Writer:   c.Repository.WriterName(),
		Counters: c.own,
	}) == nil {
		c.unsaved = false
	}
	return !c.unsaved
}

// appendOwn writes one entry of the log's own, never again when unconfirmed,
// and keeps the log within its limits as any append does: nothing may follow it.
func (c *Capability) appendOwn(entry audit.Entry) bool {
	if c.add([]audit.Entry{entry}) != nil {
		c.failed(1)
		return false
	}
	c.prune()
	c.publish()
	return true
}

// failed counts a failure of the log's own work and publishes the count.
func (c *Capability) failed(dropped int64) {
	c.count(audit.Counters{
		WriteFailures:  1,
		DroppedEntries: dropped,
	})
}

// add writes entries. A write that failed may have written a part.
func (c *Capability) add(entries []audit.Entry) error {
	c.known = false
	c.forget()
	return c.Repository.AppendEntries(entries)
}

func (c *Capability) prune() {
	c.pruned, c.known = c.Clock.Now(), false
	c.forget()
	if c.Repository.PruneSegments() != nil {
		c.failed(0)
	}
}

// keep stores a writer's counters as its diagnostics file. It reports false for
// a file that could not be written; counters it cannot read are not kept.
func (c *Capability) keep(writer string, counters []byte) bool {
	if len(counters) == 0 {
		return true
	}
	c.forget()
	value, ok := audit.ParseCounters(counters)
	return ok && audit.Writer(writer) && c.Repository.SaveCounters(repoport.SaveCountersParams{
		Writer:   writer,
		Counters: value,
	}) == nil
}

// owe adds to the log's own counters, which the next publish stores.
func (c *Capability) owe(counted audit.Counters) {
	if !counted.Empty() {
		c.own.Add(counted)
		c.unsaved = true
	}
}

// count adds to the log's own counters and publishes them.
func (c *Capability) count(counted audit.Counters) {
	if counted.Empty() {
		return
	}
	c.owe(counted)
	c.publish()
}
