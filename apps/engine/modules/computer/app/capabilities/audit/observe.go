package audit

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Observe reads at most one process's end and appends it. It runs no command and
// changes no result of the operation that started the process. A read that
// cannot be trusted is not asked for again. Calls do not overlap. recorded is what
// the turn's write answered, empty where it wrote nothing.
func (c *Capability) Observe(ctx context.Context) (recorded string, err error) {
	if err := c.open(); err != nil {
		return "", err
	}
	if err := ready(ctx); err != nil {
		return "", err
	}
	reference, due := c.next()
	if !due {
		return "", nil
	}
	fact, found := c.Ends.ProcessEnd(ctx, reference)
	if !found {
		return "", nil
	}
	settled := fact
	settled.Damaged = false
	if ctx.Err() != nil || !audit.Admissible(reference, settled) {
		c.observed(reference, "", "")
		return "", nil
	}
	result := c.record(reference, fact)
	c.observed(reference, audit.SourceOf(fact.Client), result)
	return result, nil
}

func (c *Capability) observed(reference audit.Reference, source audit.Source, result string) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if result == "" {
		c.observer.Lost(reference)
		return
	}
	c.observer.Observed(reference, source, result)
}

// next publishes what is owed, does the daily retention and admits one process
// whose end to read.
func (c *Capability) next() (audit.Reference, bool) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	c.publish()
	if c.Clock.Now().Sub(c.pruned) >= audit.Day {
		c.prune()
	}
	if c.Ends == nil {
		return audit.Reference{}, false
	}
	if c.known {
		return c.observer.Next(c.executions, c.Clock.Now().UnixMilli())
	}
	read := c.read(c.current())
	if read.Incomplete {
		return audit.Reference{}, false
	}
	entries := slices.DeleteFunc(slices.Clone(read.Entries), func(entry audit.Entry) bool {
		// The end of an earlier start may be in a line that cannot be read.
		return entry.Execution == nil || entry.Kind == "computer_shell_start" && !read.TrustedStart(entry)
	})
	if read.Corrupt == 0 {
		c.executions, c.known = entries, true
	}
	return c.observer.Next(entries, c.Clock.Now().UnixMilli())
}

// unknownLimit is how many uncertain observations one lifetime fences before it
// records no more.
const unknownLimit = 1024

// record appends the end of one process to the log that holds its start:
// recorded, duplicate, conflict, unavailable (nothing was written) or unknown.
// An uncertain write is never repeated.
func (c *Capability) record(reference audit.Reference, fact audit.Fact) string {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if !audit.Admissible(reference, fact) {
		return audit.Unavailable
	}
	key := audit.Named(fact.BuildID, fact.RuntimeID, fact.OperationID)
	if c.unknown[key] {
		return audit.AppendUnknown
	}
	if len(c.unknown) >= unknownLimit {
		return audit.Unavailable
	}
	read := c.read(c.current())
	// A damaged line can hold the end only of a process started before it.
	// The other client may have tried the same operation ID.
	source := audit.SourceOf(fact.Client)
	if read.Incomplete || !slices.ContainsFunc(read.Entries, func(entry audit.Entry) bool {
		return read.TrustedStart(entry) && entry.Source == string(source) && audit.About(entry, fact)
	}) {
		return audit.Unavailable
	}
	if n := slices.IndexFunc(read.Entries, func(entry audit.Entry) bool {
		return entry.Kind == "computer.process.terminal" && entry.Source == string(source) && audit.About(entry, fact)
	}); n >= 0 {
		return audit.Repeat(read.Entries[n], fact)
	}
	entry, ok := audit.Terminal(c.Repository.NewID(), c.Clock.Now().UnixMilli(), source, reference, fact)
	if !ok {
		return audit.Unavailable
	}
	if c.add([]audit.Entry{entry}) != nil {
		c.unknown[key] = true
		c.failed(1)
		return audit.AppendUnknown
	}
	c.prune()
	if !slices.ContainsFunc(c.read(c.current()).Entries, func(each audit.Entry) bool { return each.ID == entry.ID }) {
		c.unknown[key] = true
		return audit.AppendUnknown
	}
	return "recorded"
}
