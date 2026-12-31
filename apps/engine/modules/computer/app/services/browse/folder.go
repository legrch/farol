package browse

import (
	"context"
	"errors"
	"slices"

	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"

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
	inspect(ctx context.Context, workspaceID, relativePath string) (*ListResult, error)
	List(context.Context, ListQuery) (*ListResult, error)
	search(ctx context.Context, workspaceID, relativePath, pattern string) (*hits, error)
	snapshot(ctx context.Context, workspaceID, relativePath string) (*content, error)
}

// Folders reads folders for the folder commands, under the approval published at
// the asked generation.
type Folders struct {
	Publication capability.FolderPublication
	Native      store.Folders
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
	code, _, excluded := browsing.Disclosed(err)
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

func (l *ListResult) folderRoot() capability.FolderRoot {
	return capability.FolderRoot{Path: l.Root, Device: l.RootIdentity.Device, Inode: l.RootIdentity.Inode}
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
	found, err := reads.inspect(ctx, scope.WorkspaceID, scope.RelativePath)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	inspection := &capability.FolderInspection{Root: found.folderRoot(), WritableByOthers: found.WritableByOthers}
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
	return &capability.FolderListing{Root: found.folderRoot(), Entries: slices.Clone(found.Entries), Truncated: found.Truncated}, nil
}

// Search reads the bounded matches of one directory or file.
func (f Folders) Search(ctx context.Context, scope capability.FolderScope) (*capability.FolderMatches, error) {
	reads, err := f.open(ctx, scope)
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

// Snapshot identifies the raw bytes of one file and returns none of them.
func (f Folders) Snapshot(ctx context.Context, scope capability.FolderScope) (*capability.FolderContent, error) {
	reads, err := f.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.snapshot(ctx, scope.WorkspaceID, scope.RelativePath)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.workspaceID, found.relativePath) || found.bytes > snapshotBytes {
		return nil, crossed
	}
	return &capability.FolderContent{Root: root(found.root), WorkspaceID: found.workspaceID, RelativePath: found.relativePath,
		Bytes: found.bytes, SHA256: found.sha256}, nil
}
