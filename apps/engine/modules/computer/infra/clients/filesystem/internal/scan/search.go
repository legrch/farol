package scan

import (
	"context"
	"errors"
	"regexp"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// Search is one search under way: what it looks for, where, and what it has found.
type Search struct {
	Ctx      context.Context
	Deadline time.Time
	// AfterRead runs after each file is read; it is a fault point.
	AfterRead   func()
	Root        int
	Policy      policy.Policy
	Expression  *regexp.Regexp
	Result      *clientport.SearchResult
	entries     int
	directories int
	bytes       int
	output      int
	stop        bool
	// stores are the repository directories to search last. What is passed over
	// inside them is Git's own and goes into discarded, not into the result.
	stores    []searchStore
	inStore   bool
	discarded folder.Unshown
}

// unshown is where what the walk passes over is counted.
func (s *Search) unshown() *folder.Unshown {
	if s.inStore {
		return &s.discarded
	}
	return &s.Result.Unshown
}

func (s *Search) checkpoint() error {
	if err := walk.Cancelled(s.Ctx); err != nil {
		return err
	}
	// What was proven by the deadline is answered; the rest is a gap.
	if !time.Now().Before(s.Deadline) {
		s.Result.ScanLimited, s.Result.Unshown.StoppedEarly, s.stop = true, true, true
	}
	return nil
}

// unreadable reports a file that the account cannot open, a gap in the scan.
func (s *Search) unreadable(err error) bool {
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure.Reason != walk.PermissionDenied {
		return false
	}
	s.Result.ScanLimited = true
	return true
}

// gap reports that something the walk met below the selected path cannot be
// proven: it changed while it was read, or the account cannot open it. The
// result then says that the scan has a gap and holds nothing from it. What a
// request names itself is still refused.
func (s *Search) gap(err error) bool {
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Code {
	case "WORKSPACE_RACE_DETECTED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_PATH_REFUSED":
		s.Result.ScanLimited = true
		return true
	}
	return false
}

// searchMark is what the result held, and the stores still to search, before a
// directory was walked.
type searchMark struct {
	matches int
	output  int
	stores  int
	limited bool
	unshown folder.Unshown
}

func (s *Search) mark() searchMark {
	return searchMark{len(s.Result.Matches), s.output, len(s.stores), s.Result.ResultLimited, s.Result.Unshown}
}

// drop takes back what was found since mark. Where those matches had filled the
// result, there is room again and the walk goes on.
func (s *Search) drop(mark searchMark) {
	if s.Result.ResultLimited && !mark.limited {
		s.stop = false
	}
	s.Result.Matches, s.output, s.Result.ResultLimited = s.Result.Matches[:mark.matches], mark.output, mark.limited
	s.stores = s.stores[:mark.stores]
	// That the search stopped early stays true of the whole of it.
	stopped := s.Result.Unshown.StoppedEarly
	s.Result.Unshown = mark.unshown
	s.Result.Unshown.StoppedEarly = stopped
}
