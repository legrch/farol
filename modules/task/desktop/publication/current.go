package publication

import (
	"context"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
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

// Found is what one visit of the publication's owner hands over under its
// fence: the fence facts and the selection the publication carries, nil where it
// carries none. Visit.Selected is derived from Snapshot.
type Found[S any] struct {
	Visit
	Snapshot *S
	Read     *wire.TaskCodexReadSelection
}

// Current copies both projections in ONE visit under the same negative fence,
// then binds them to this read's host and scratch. owned reports that there is a
// publication owner to visit. visit takes only that owner's fence and state
// mutexes and performs no IO, clock callback, Task/Chat reentry or wait on the
// effects lock. Known identical metadata may be republished without replacing a
// retained Task client; a withdrawn or unknown owner cannot. No caller retains
// the publication's own pointers after the locks release.
func Current[S interface{ WithRoute(string, string) S }](ctx context.Context, owned bool, hostID, scratch string, visit func(func(Found[S]) error) error) (S, *wire.TaskCodexReadSelection, error) {
	var snapshot, none S
	if !owned {
		return none, nil, task.ErrUnavailable
	}
	if err := Requested(ctx, hostID, scratch); err != nil {
		return none, nil, err
	}
	var read *wire.TaskCodexReadSelection
	err := visit(func(found Found[S]) error {
		found.Selected = found.Snapshot != nil
		if err := Readable(found.Visit); err != nil {
			return err
		}
		snapshot = *found.Snapshot
		read = Copy(found.Read)
		return nil
	})
	if err != nil {
		return none, nil, err
	}
	return snapshot.WithRoute(hostID, scratch), read, nil
}
