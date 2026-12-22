package publication

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/task/domain/task"
)

// Requested reports whether a read may visit the current publication at all.
func Requested(ctx context.Context, hostID, scratch string) error {
	if ctx == nil || ctx.Err() != nil || !ValidRoute(hostID, scratch) {
		return task.ErrUnavailable
	}
	return nil
}

// Visit is what one visit found under the publication's fence.
type Visit struct {
	Unknown, Exhausted bool
	// Published and Selected report a publication and its Task selection.
	Published, Selected bool
	// Fence is the fence of that publication and Revision the one now held.
	Fence    string
	Revision uint64
}

// Readable refuses a visit that may not be read. An in-doubt owner stays unknown;
// anything withdrawn or superseded is unavailable. The Computer active bit and
// journal revisions are NOT the Task selection identity.
func Readable(v Visit) error {
	if v.Unknown {
		return task.ErrUnknown
	}
	if v.Exhausted || !v.Published || !v.Selected || v.Fence != strconv.FormatUint(v.Revision, 10) || v.Revision == 0 {
		return task.ErrUnavailable
	}
	return nil
}
