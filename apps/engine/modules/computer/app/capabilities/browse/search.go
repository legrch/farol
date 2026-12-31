package browse

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// The bound of the matches on the wire the desktop reads through.
const searchMatches = 100

type searchMatch struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

// hits are the bounded matches of one search.
type hits struct {
	workspaceID, relativePath, pattern string
	root                               port.Root
	matches                            []searchMatch
	resultLimited, scanLimited         bool
}

// Search reads the bounded matches of one directory or file.
func (c *Capability) Search(ctx context.Context, scope capability.FolderScope) (*capability.FolderMatches, error) {
	reads, err := c.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.search(ctx, scope.WorkspaceID, scope.RelativePath, scope.Pattern)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.workspaceID, found.relativePath) || found.pattern != scope.Pattern || len(found.matches) > searchMatches {
		return nil, crossed
	}
	matches := &capability.FolderMatches{Root: root(found.root), ResultLimited: found.resultLimited, ScanLimited: found.scanLimited,
		Matches: make([]rules.Match, len(found.matches))}
	for i, match := range found.matches {
		matches.Matches[i] = rules.Match{Path: match.Path, Line: match.Line, Text: match.Text, Truncated: match.Truncated}
	}
	return matches, nil
}

// search searches one approved scope; it changes no state. It uses the same
// current owner publication and fixed Settings lease as List. It grants no
// Task/Turn authority and invokes only the selected native Search, with no
// interpreter or alternate producer fallback.
func (s *reading) search(ctx context.Context, workspaceID, relativePath, pattern string) (*hits, error) {
	if s == nil || s.current == nil || s.native == nil || s.clock == nil {
		return nil, browsing.Unavailable()
	}
	if err := active(ctx, s.clock.Now()); err != nil {
		return nil, err
	}
	if !authority.OwnerIdentifier(workspaceID, 120) || !browsing.Relative(relativePath) {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	if !workspace.ValidPattern(pattern, workspace.Bytes) {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "contract")
	}
	var initial authority.Approval
	var descriptor client.Descriptor
	var target string
	var deadline time.Time
	err := s.withCurrent(ctx, func(a authority.Approval) error {
		now := s.clock.Now()
		if err := active(ctx, now); err != nil {
			return err
		}
		w, found := authority.FindApproved(a, workspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "computer-approval")
		}
		target = browsing.Join(w.Root, relativePath)
		if err := authority.AuthorizeOwnerSearch(a, workspaceID, target, now); err != nil {
			return err
		}
		initial = a.Clone()
		deadline = now.Add(authority.OrdinaryExecutionLifetime)
		if a.ExpiresAt.Before(deadline) {
			deadline = a.ExpiresAt
		}
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		descriptor = client.Descriptor{FilePolicy: a.FilePolicy, WorkspaceID: w.WorkspaceID, Root: w.Root,
			ApprovedRoot: port.Root{Path: w.Root, Device: w.RootIdentity.Device, Inode: w.RootIdentity.Inode}}
		for _, e := range a.ExcludedPaths {
			if e.WorkspaceID == w.WorkspaceID && authority.Within(w.Root, e.Path) && e.Path != w.Root {
				descriptor.DeniedPaths = append(descriptor.DeniedPaths, strings.TrimPrefix(e.Path, w.Root+"/"))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := liveLease(ctx, s.clock.Now(), deadline); err != nil {
		return nil, err
	}
	nativeRequest := client.SearchRequest{Workspace: descriptor, RelativePath: relativePath, Pattern: pattern}
	nativeRequest.Workspace.DeniedPaths = slices.Clone(descriptor.DeniedPaths)
	checked, err := s.native.Search(ctx, nativeRequest)
	if err != nil {
		return nil, searchNativeFailure(err)
	}
	if checked == nil || checked.Binding == nil || len(checked.Matches) > workspace.MaxMatches {
		return nil, malformed()
	}
	// Capture every native value before another current-authority callback.
	// Neither the producer nor a callback can replace validated output afterward.
	binding := *checked.Binding
	matches := append([]client.SearchMatch{}, checked.Matches...)
	resultLimited, scanLimited := checked.ResultLimited, checked.ScanLimited
	if binding.RelativePath != relativePath || binding.Root != descriptor.Root || binding.ApprovedRoot != descriptor.ApprovedRoot {
		return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
	}
	for _, match := range matches {
		if !browsing.Relative(match.Path) || !workspace.ValidMatch(relativePath, match.Path, match.Line, match.Text) {
			return nil, malformed()
		}
		if err := authority.AuthorizeOwnerSearch(initial, workspaceID, browsing.Join(descriptor.Root, match.Path), s.clock.Now()); err != nil {
			return nil, err
		}
	}
	var result *hits
	err = s.withCurrent(ctx, func(current authority.Approval) error {
		now := s.clock.Now()
		if err := liveLease(ctx, now, deadline); err != nil {
			return err
		}
		if !authority.SameApprovalPolicy(initial, current) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-approval")
		}
		if err := authority.AuthorizeOwnerSearch(current, workspaceID, target, now); err != nil {
			return err
		}
		out := make([]searchMatch, len(matches))
		for i, match := range matches {
			out[i] = searchMatch{Path: match.Path, Line: match.Line, Text: match.Text, Truncated: match.Truncated}
		}
		result = &hits{workspaceID: workspaceID, relativePath: relativePath, pattern: pattern,
			root: witnessedRoot(binding), matches: out, resultLimited: resultLimited, scanLimited: scanLimited}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := liveLease(ctx, s.clock.Now(), deadline); err != nil {
		return nil, err
	}
	return result, nil
}

func searchNativeFailure(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) && f != nil && f.Source == "native-workspace" {
		switch f.Code {
		case "WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_REQUEST_CANCELLED",
			"WORKSPACE_PATH_REFUSED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND",
			"WORKSPACE_RACE_DETECTED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_FILE_TOO_LARGE",
			"WORKSPACE_NOT_TEXT", "WORKSPACE_NOT_A_FILE", "WORKSPACE_SEARCH_TIMEOUT":
			return authority.Fail(f.Code, f.Source)
		}
	}
	return malformed()
}
