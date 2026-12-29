package filesystem

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	folderdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

var _ store.Files = (*Workspace)(nil)

// Search is descriptor-bound, with the active helper's file/scan/result bounds.
// It searches LF-delimited UTF-8 lines and returns workspace-relative paths.
// Result flags are independent: neither an empty nor a partial result proves
// absence. Like List/Read, this is not an atomic snapshot of the whole tree.
func (w *Workspace) Search(ctx context.Context, request store.SearchRequest) (*store.SearchResponse, error) {
	return w.search(ctx, request, nil)
}

func (w *Workspace) SearchScratch(ctx context.Context, request store.SearchRequest, binding store.ScratchReadBinding) (*store.SearchResponse, error) {
	leaf := mutation.ScratchPath(binding.RunID)
	if !validScratchReadBinding(binding) || (request.RelativePath != leaf+"/check.txt" && request.RelativePath != leaf) {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	return w.search(ctx, request, &binding)
}

func (w *Workspace) search(ctx context.Context, request store.SearchRequest, scratch *store.ScratchReadBinding) (*store.SearchResponse, error) {
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	expression, err := searchExpression(request.Pattern)
	if err != nil {
		return nil, err
	}
	parts, err := components(request.RelativePath, false, true)
	if err != nil {
		return nil, err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return nil, err
	}
	if p.denies(parts) {
		return nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	// The wait holds nothing of the workspace, and the search's own time starts
	// after it.
	leave, end, err := w.searches.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	root, binding, err := openedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	binding.RelativePath = request.RelativePath
	// A search that waited has less than its own time left of its lease.
	deadline := time.Now().Add(searchTime)
	if !end.IsZero() && end.Before(deadline) {
		deadline = end
	}
	scan := searchScan{ctx: ctx, deadline: deadline, workspace: w, root: root, policy: p, expression: expression, result: &store.SearchResponse{Binding: binding, Matches: make([]store.SearchMatch, 0)}, scratch: scratch}
	if len(parts) == 0 {
		if p.exact != nil {
			return nil, refusal("WORKSPACE_PATH_REFUSED")
		}
		err = scan.directory(root, nil, nil, 0)
	} else {
		parent, openErr := walk(root, parts[:len(parts)-1])
		if openErr != nil {
			return nil, openErr
		}
		defer unix.Close(parent)
		var listed unix.Stat_t
		if err := unix.Fstatat(parent, parts[len(parts)-1], &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, openError(err)
		}
		if scratch != nil && listed.Mode&unix.S_IFMT != unix.S_IFREG && listed.Mode&unix.S_IFMT != unix.S_IFDIR {
			return nil, refusal("WORKSPACE_RACE_DETECTED")
		}
		if listed.Mode&unix.S_IFMT == unix.S_IFDIR {
			if p.exact != nil {
				return nil, refusal("WORKSPACE_PATH_REFUSED")
			}
			// Load root-to-parent ignore rules, as the native helper does. Explicit
			// directory selection bypasses ignore on that directory, not its children.
			var rules []searchIgnoreRule
			if scratch == nil {
				var ruleErr error
				rules, ruleErr = scan.ancestorRules(parts[:len(parts)-1])
				if ruleErr != nil {
					return nil, ruleErr
				}
			}
			child, openErr := directory(parent, parts[len(parts)-1])
			if openErr != nil {
				return nil, openErr
			}
			opened, statErr := stat(child)
			if statErr != nil || !stable(listed, opened) {
				unix.Close(child)
				return nil, refusal("WORKSPACE_RACE_DETECTED")
			}
			if scratch != nil {
				fixture, _, openErr := regular(child, "check.txt")
				if openErr != nil {
					unix.Close(child)
					return nil, refusal("WORKSPACE_RACE_DETECTED")
				}
				matches := scratchOpenedMatches(root, child, fixture, *scratch)
				unix.Close(fixture)
				if !matches {
					unix.Close(child)
					return nil, refusal("WORKSPACE_RACE_DETECTED")
				}
			}
			err = scan.directory(child, parts, rules, 0)
			unix.Close(child)
		} else {
			before, statErr := stat(parent)
			if statErr != nil {
				return nil, refusal("WORKSPACE_PATH_REFUSED")
			}
			if !p.permitsFile(request.RelativePath) {
				return nil, refusal("WORKSPACE_PATH_REFUSED")
			}
			err = scan.file(parent, parts[len(parts)-1], request.RelativePath, true)
			if err == nil {
				err = scan.recheckDirectory(parent, parts[:len(parts)-1], before)
			}
		}
	}
	if err != nil {
		if rootErr := recheckBinding(request.Workspace, binding); rootErr != nil {
			return nil, rootErr
		}
		return nil, err
	}
	if err := recheckBinding(request.Workspace, binding); err != nil {
		return nil, err
	}
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	return scan.result, nil
}

type searchScan struct {
	ctx                                 context.Context
	deadline                            time.Time
	workspace                           *Workspace
	root                                int
	policy                              policy
	expression                          *regexp.Regexp
	result                              *store.SearchResponse
	entries, directories, bytes, output int
	stop                                bool
	scratch                             *store.ScratchReadBinding
	// stores are the repository directories to search last. What is passed over
	// inside them is Git's own and goes into discarded, not into the result.
	stores    []searchStore
	inStore   bool
	discarded folderdomain.Unshown
}

// unshown is where what the walk passes over is counted.
func (s *searchScan) unshown() *folderdomain.Unshown {
	if s.inStore {
		return &s.discarded
	}
	return &s.result.Unshown
}

func (s *searchScan) checkpoint() error {
	if err := cancelled(s.ctx); err != nil {
		return err
	}
	// What was proven by the deadline is answered; the rest is a gap.
	if !time.Now().Before(s.deadline) {
		s.result.ScanLimited, s.result.Unshown.StoppedEarly, s.stop = true, true, true
	}
	return nil
}

// unreadable reports a file that the account cannot open, a gap in the scan.
func (s *searchScan) unreadable(err error) bool {
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure.Reason != permissionDenied {
		return false
	}
	s.result.ScanLimited = true
	return true
}

// gap reports that something the walk met below the selected path cannot be
// proven: it changed while it was read, or the account cannot open it. The
// result then says that the scan has a gap and holds nothing from it. What a
// request names itself is still refused, and the self-test's scratch search has
// no gaps.
func (s *searchScan) gap(err error) bool {
	var failure *authority.Failure
	if s.scratch != nil || !errors.As(err, &failure) {
		return false
	}
	switch failure.Code {
	case "WORKSPACE_RACE_DETECTED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_PATH_REFUSED":
		s.result.ScanLimited = true
		return true
	}
	return false
}

// searchMark is what the result held, and the stores still to search, before a
// directory was walked.
type searchMark struct {
	matches, output, stores int
	limited                 bool
	unshown                 folderdomain.Unshown
}

func (s *searchScan) mark() searchMark {
	return searchMark{len(s.result.Matches), s.output, len(s.stores), s.result.ResultLimited, s.result.Unshown}
}

// drop takes back what was found since mark. Where those matches had filled the
// result, there is room again and the walk goes on.
func (s *searchScan) drop(mark searchMark) {
	if s.result.ResultLimited && !mark.limited {
		s.stop = false
	}
	s.result.Matches, s.output, s.result.ResultLimited = s.result.Matches[:mark.matches], mark.output, mark.limited
	s.stores = s.stores[:mark.stores]
	// That the search stopped early stays true of the whole of it.
	stopped := s.result.Unshown.StoppedEarly
	s.result.Unshown = mark.unshown
	s.result.Unshown.StoppedEarly = stopped
}
