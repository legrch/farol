package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Append makes the row of each event and stores those that fit the schema, once.
// A failed write leaves every one of them unknown. What a row could not be, or
// could not be kept as, is counted here, for the writer that handed it in only
// said what happened.
//
// givenUp tells whether the answer to this batch was given up, and is nil where
// the writer always waits for it.
func (c *Capability) Append(ctx context.Context, writer string, items []audit.Item, counters []byte, givenUp func() bool) ([]string, bool, error) {
	if err := c.open(); err != nil {
		return nil, false, err
	}
	if err := ready(ctx); err != nil {
		return nil, false, err
	}
	if len(items) > audit.BatchEntries {
		return nil, false, errUnavailable
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	answers := make([]string, len(items))
	labels := c.current()
	var counted audit.Counters
	var entries []audit.Entry
	var admitted []int
	var uncertain int64
	for n, item := range items {
		event, ok := audit.Observed(item.Event, item.Workspace, labels, c.Repository.NewID())
		if event.Unmapped {
			counted.UnmappedCodes++
		}
		if !ok || !item.Admits(event.Row) {
			answers[n] = audit.AppendRefused
			counted.Add(audit.Unfit(event))
			continue
		}
		if event.Uncertain {
			uncertain++
		}
		entries, admitted = append(entries, event.Row), append(admitted, n)
	}
	outcome := audit.AppendKept
	if len(entries) > 0 {
		if c.add(entries) != nil {
			outcome = audit.AppendUnknown
			counted.WriteFailures++
			counted.DroppedEntries += int64(len(entries))
			counted.UnrecordedUncertainEntries += uncertain
		}
		for _, n := range admitted {
			answers[n] = outcome
		}
		c.prune()
	}
	saved := c.keep(writer, counters)
	c.publish()
	if givenUp == nil {
		c.count(counted)
		return answers, saved, nil
	}
	// One batch has one counter. Asked here, under the Gate and after every wait
	// for the disk that the batch makes: a writer that was given up on counts
	// what this batch lost, and only it cannot see a code the log has no place
	// for. Nothing waits after the question, so the count stays owed to the disk
	// until the next turn of the log's work, or the end of the backend.
	if givenUp() {
		counted = audit.Counters{UnmappedCodes: counted.UnmappedCodes}
	}
	c.owe(counted)
	return answers, saved, nil
}
