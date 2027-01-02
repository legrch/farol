package audit

import (
	"context"
	"crypto/sha256"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// errExpired refuses a page of a snapshot that is no longer held.
var errExpired = failure.New(failure.Refused, "OPERATION_SNAPSHOT_EXPIRED")

// Snapshot is one page of the retained log: the first one, or the one at cursor.
// known is the revision the reader already holds. It never prunes.
func (c *Capability) Snapshot(ctx context.Context, params capabilityport.SnapshotParams) (*audit.Page, error) {
	if err := c.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if params.Cursor != "" {
		if page, held := audit.Further(c.held, params.Cursor); held {
			return page, nil
		}
		return nil, errExpired
	}
	last := c.newest()
	read := c.take(params.Writer)
	// What is answered now is the newest, also where an earlier read is it.
	c.hold(read)
	if params.Known == read.Revision {
		return &audit.Page{
			Revision:  read.Revision,
			Names:     read.Names,
			Unchanged: true,
		}, nil
	}
	// An older revision, or one of another backend, is answered in full.
	if params.Known != "" && params.Known == last.Revision {
		if delta := audit.Lacking(last, read); delta != nil {
			read.Since, read.Delta = last.Revision, delta
			c.hold(read)
			return read.Page(last.Revision, 0), nil
		}
	}
	return read.Page("", 0), nil
}

// heldLimit is how many snapshots stay pageable: one per reader that may be in
// the middle of one.
const heldLimit = 4

// mark is the state a snapshot for writer depends on, all but the time: the
// files of the log, the owner's index and the log's own counts. It is empty
// where the files cannot be told.
func (c *Capability) mark(writer string, labels []audit.Label) string {
	files := c.Repository.FindMark([]string{writer, c.Repository.WriterName()})
	if files == nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(*files), fields.Marshal(struct {
		Writer string
		Labels []audit.Label
		Own    audit.Counters
	}{writer, labels, c.own})...))
	return string(sum[:])
}

// hold keeps read as the newest of the reads that can be paged.
func (c *Capability) hold(read audit.Held) {
	c.held = slices.DeleteFunc(c.held, func(each audit.Held) bool { return each.Revision == read.Revision })
	c.held = append(c.held, read)
	if len(c.held) > heldLimit {
		c.held = c.held[1:]
	}
}

// newest is the read answered last, the only one a delta builds on.
func (c *Capability) newest() audit.Held {
	if len(c.held) == 0 {
		return audit.Held{}
	}
	return c.held[len(c.held)-1]
}

// take is the log as it is now, kept for its further pages. While the log is in
// the state of a held read, that read is it: no file is read and no entry is
// made again. A revision names one read of this backend, so that no other
// backend's reader is answered with a delta.
func (c *Capability) take(writer string) audit.Held {
	labels, now := c.current(), c.Clock.Now().UnixMilli()
	// The state is told before the read and again after it: a read stands for a
	// state only where nothing changed while it was made.
	mark := c.mark(writer, labels)
	for _, each := range c.held {
		if mark != "" && each.Mark == mark && each.From <= now && now < each.Until {
			c.hold(each)
			return each
		}
	}
	read, last := c.read(labels, writer), c.newest()
	if read.Counters.RecentRejections == nil {
		read.Counters.RecentRejections = []audit.Rejection{}
	}
	out := audit.Held{
		Rows:       read.Entries,
		Entries:    audit.Written(read.Entries, last),
		Counters:   fields.Marshal(read.Counters),
		Corrupt:    read.Corrupt,
		Incomplete: read.Incomplete,
		Names:      audit.Names(labels),
	}
	if mark != "" && now < read.Until && c.mark(writer, labels) == mark {
		out.Mark, out.From, out.Until = mark, now, read.Until
	}
	if last.Revision != "" && audit.Alike(last, out) {
		out.Revision, out.Since, out.Delta = last.Revision, last.Since, last.Delta
	} else {
		c.reads++
		out.Revision = c.Generation + "." + strconv.Itoa(c.reads)
	}
	c.hold(out)
	return out
}
