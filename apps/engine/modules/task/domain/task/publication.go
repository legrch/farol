package task

import (
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// ReadRoute reports whether a host and private scratch may name a read of the
// current publication. valid is the identifier rule of the host.
func ReadRoute(valid func(string) bool, hostID, scratch string) bool {
	return valid(hostID) && Text(scratch, 4096) && strings.TrimSpace(scratch) == scratch && CleanAbsolutePath(scratch)
}

// CleanAbsolutePath accepts a clean absolute path below the root.
func CleanAbsolutePath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	for _, segment := range strings.Split(p[1:], "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// Visit is what one visit found under a publication's fence.
type Visit struct {
	// Withdrawing is a withdrawal that waits with the fence still in place.
	Unknown     bool
	Exhausted   bool
	Withdrawing bool
	// Published and Selected report a publication and its Task selection.
	Published bool
	Selected  bool
	// Fence is the fence of that publication and Revision the one now held.
	Fence    string
	Revision uint64
}

// Readable refuses a visit that may not be read. An in-doubt owner stays unknown;
// anything withdrawn or superseded is unavailable. The Computer active bit and
// journal revisions are NOT the Task selection identity.
func Readable(v Visit) error {
	if v.Unknown {
		return domain.ErrUnknown
	}
	if v.Exhausted || v.Withdrawing || !v.Published || !v.Selected || v.Fence != strconv.FormatUint(v.Revision, 10) || v.Revision == 0 {
		return domain.ErrUnavailable
	}
	return nil
}
