package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Notice writes the notice of each interrupted command once. Only a log that was
// read whole can tell that a notice is not there yet. It settles, replays and
// changes nothing of the commands themselves.
func (c *Capability) Notice(ctx context.Context) (recorded bool, err error) {
	if err := c.open(); err != nil {
		return false, err
	}
	if err := ready(ctx); err != nil {
		return false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	read, now := c.read(c.current()), c.Clock.Now().UnixMilli()
	if read.Incomplete {
		return false, nil
	}
	commands := map[string]int64{}
	if c.Interrupted != nil {
		for key, began := range c.Interrupted.UnsettledWrites() {
			commands[key] = began.UnixMilli()
		}
	}
	missing := audit.Unnoticed(read.Entries, commands, now, c.Limits.Cutoff(now))
	// The desktop knows of commands that the journal does not name: one notice
	// stands for all of them.
	if len(commands) == 0 && !audit.Noticed(read.Entries) {
		missing = []string{c.Repository.NewID()}
	}
	for _, id := range missing {
		if !c.appendOwn(audit.Interrupted(id, now)) {
			// The notice is of an unknown outcome: a lost one is counted as such.
			c.count(audit.Counters{UnrecordedUncertainEntries: 1})
			return recorded, nil
		}
		recorded = true
	}
	return recorded, nil
}
