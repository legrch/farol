package browse

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// The bounds of the wire the desktop reads through.
const (
	snapshotBytes = 262144
	searchMatches = 100
)

// reader is what one folder command reads with.
type reader interface {
	Inspect(context.Context, InspectQuery) (*InspectResult, error)
	List(context.Context, ListQuery) (*ListResult, error)
	Search(context.Context, SearchQuery) (*SearchResult, error)
	Snapshot(context.Context, SnapshotQuery) (*SnapshotResult, error)
}

// Folders reads folders for the folder commands, under the approval published at
// the asked generation.
type Folders struct {
	Publication capability.FolderPublication
	Native      store.Workspace
	Clock       func() port.Clock
	// reading reads under a lease; nil is the browsing Service.
	reading func(capability.CurrentOwnerApproval) reader
}

var _ capability.FolderBrowser = Folders{}

// lower keeps the code of a refusal; anything else leaves the read unknown.
func lower(err error) error {
	var refusal *rules.Failure
	if errors.As(err, &refusal) {
		return &rules.Failure{Code: refusal.Code, Unknown: refusal.Unknown}
	}
	return &rules.Failure{Code: rules.CodeReadFailed, Unknown: true}
}

// unread is a failure of the reading: its code where it may be disclosed, and an
// exclusion named as one.
func unread(err error) error {
	code, _, excluded := Disclosed(err)
	if excluded {
		return &rules.Failure{Code: rules.CodePathExcluded}
	}
	return &rules.Failure{Code: code}
}

// crossed is a reply that does not answer the asked read.
var crossed = &rules.Failure{Code: rules.CodeReadFailed, Unknown: true}

// open renews the owner approval and reads under the publication in force at the
// generation.
func (f Folders) open(ctx context.Context, scope capability.FolderScope) (reader, error) {
	if f.Publication == nil || f.Native == nil || f.Clock == nil {
		return nil, &rules.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
	}
	// The look comes first: no renewal is spent on a generation nobody
	// published.
	found, err := f.Publication.Published(ctx, scope.Generation)
	if err != nil {
		return nil, lower(err)
	}
	if err = f.Publication.Renew(ctx); err != nil {
		return nil, lower(err)
	}
	lease, err := f.Publication.Lease(ctx, found)
	if err != nil {
		return nil, lower(err)
	}
	if f.reading != nil {
		return f.reading(lease), nil
	}
	return New(lease, f.Native, f.Clock()), nil
}

func root(found port.Root) capability.FolderRoot {
	return capability.FolderRoot{Path: found.Path, Device: found.Device, Inode: found.Inode}
}

func asked(scope capability.FolderScope, workspaceID, relativePath string) bool {
	return workspaceID == scope.WorkspaceID && relativePath == scope.RelativePath
}

// Inspect reads the physical access of one directory.
func (f Folders) Inspect(ctx context.Context, scope capability.FolderScope) (*capability.FolderInspection, error) {
	reads, err := f.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.Inspect(ctx, InspectQuery{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	inspection := &capability.FolderInspection{Root: root(found.Root), WritableByOthers: found.WritableByOthers}
	if git := found.GitMetadata; git != nil {
		inspection.Git = &authority.GitMetadata{GitDirectory: git.GitDirectory, CommonDirectory: git.CommonDirectory}
	}
	return inspection, nil
}

// List reads one directory.
func (f Folders) List(ctx context.Context, scope capability.FolderScope) (*capability.FolderListing, error) {
	reads, err := f.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.List(ctx, ListQuery{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	return &capability.FolderListing{Root: root(found.Root), Entries: slices.Clone(found.Entries), Truncated: found.Truncated}, nil
}

// Search reads the bounded matches of one directory or file.
func (f Folders) Search(ctx context.Context, scope capability.FolderScope) (*capability.FolderMatches, error) {
	reads, err := f.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.Search(ctx, SearchQuery{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath, Pattern: scope.Pattern})
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) || found.Pattern != scope.Pattern || len(found.Matches) > searchMatches {
		return nil, crossed
	}
	matches := &capability.FolderMatches{Root: root(found.Root), ResultLimited: found.ResultLimited, ScanLimited: found.ScanLimited,
		Matches: make([]capability.FolderMatch, len(found.Matches))}
	for i, match := range found.Matches {
		matches.Matches[i] = capability.FolderMatch{Path: match.Path, Line: match.Line, Text: match.Text, Truncated: match.Truncated}
	}
	return matches, nil
}

// Snapshot identifies the raw bytes of one file and returns none of them.
func (f Folders) Snapshot(ctx context.Context, scope capability.FolderScope) (*capability.FolderContent, error) {
	reads, err := f.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.Snapshot(ctx, SnapshotQuery{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) || found.Bytes > snapshotBytes {
		return nil, crossed
	}
	return &capability.FolderContent{Root: root(found.Root), WorkspaceID: found.WorkspaceID, RelativePath: found.RelativePath,
		Bytes: found.Bytes, SHA256: found.SHA256}, nil
}
