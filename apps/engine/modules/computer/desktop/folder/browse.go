// Package folder composes the owner's folder commands with what is around them:
// the browsing contract and the delivery of a guarded edit.
package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	browsect "github.com/legrch/farol/apps/engine/modules/computer/contracts/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// The bounds of the wire the desktop reads through.
const (
	snapshotBytes = 262144
	searchMatches = 100
)

// Browse reads folders through the browsing contract of the approval published
// at the asked generation. Open renews the owner approval and selects it.
type Browse struct {
	Open func(ctx context.Context, generation uint64) (*browsect.Contract, error)
}

var _ capability.FolderBrowser = Browse{}

// lower keeps the code of a refusal, and names an exclusion as one; anything else leaves the read unknown.
func lower(err error) error {
	var refusal *browsect.Failure
	if errors.As(err, &refusal) {
		if refusal.Excluded {
			return &rules.Failure{Code: rules.CodePathExcluded}
		}
		return &rules.Failure{Code: refusal.Code}
	}
	return &rules.Failure{Code: rules.CodeReadFailed, Unknown: true}
}

// crossed is a reply that does not answer the asked read.
var crossed = &rules.Failure{Code: rules.CodeReadFailed, Unknown: true}

func (b Browse) open(ctx context.Context, scope capability.FolderScope) (*browsect.Contract, error) {
	if b.Open == nil {
		return nil, &rules.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
	}
	contract, err := b.Open(ctx, scope.Generation)
	if err != nil {
		return nil, lower(err)
	}
	return contract, nil
}

func root(found browsect.Root) capability.FolderRoot {
	return capability.FolderRoot{Path: found.Path, Device: found.Device, Inode: found.Inode}
}

func asked(scope capability.FolderScope, workspaceID, relativePath string) bool {
	return workspaceID == scope.WorkspaceID && relativePath == scope.RelativePath
}

// Inspect reads the physical access of one directory.
func (b Browse) Inspect(ctx context.Context, scope capability.FolderScope) (*capability.FolderInspection, error) {
	contract, err := b.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := contract.Inspect(ctx, browsect.InspectRequest{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil {
		return nil, lower(err)
	}
	if found == nil || !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	inspection := &capability.FolderInspection{Root: root(found.Root), WritableByOthers: found.WritableByOthers}
	if git := found.GitMetadata; git != nil {
		inspection.Git = &authority.GitMetadata{GitDirectory: git.GitDirectory, CommonDirectory: git.CommonDirectory}
	}
	return inspection, nil
}

// List reads one directory.
func (b Browse) List(ctx context.Context, scope capability.FolderScope) (*capability.FolderListing, error) {
	contract, err := b.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := contract.List(ctx, browsect.ListRequest{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil {
		return nil, lower(err)
	}
	if found == nil || !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	return &capability.FolderListing{Root: root(found.Root), Entries: found.Entries, Truncated: found.Truncated}, nil
}

// Search reads the bounded matches of one directory or file.
func (b Browse) Search(ctx context.Context, scope capability.FolderScope) (*capability.FolderMatches, error) {
	contract, err := b.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := contract.Search(ctx, browsect.SearchRequest{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath, Pattern: scope.Pattern})
	if err != nil {
		return nil, lower(err)
	}
	if found == nil || !asked(scope, found.WorkspaceID, found.RelativePath) || found.Pattern != scope.Pattern || len(found.Matches) > searchMatches {
		return nil, crossed
	}
	matches := &capability.FolderMatches{Root: root(found.Root), ResultLimited: found.ResultLimited, ScanLimited: found.ScanLimited,
		Matches: make([]capability.FolderMatch, len(found.Matches))}
	for i, match := range found.Matches {
		matches.Matches[i] = capability.FolderMatch(match)
	}
	return matches, nil
}

// Snapshot identifies the raw bytes of one file and returns none of them.
func (b Browse) Snapshot(ctx context.Context, scope capability.FolderScope) (*capability.FolderContent, error) {
	contract, err := b.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := contract.Snapshot(ctx, browsect.SnapshotRequest{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath})
	if err != nil {
		return nil, lower(err)
	}
	if found == nil || !asked(scope, found.WorkspaceID, found.RelativePath) || found.Bytes > snapshotBytes {
		return nil, crossed
	}
	return &capability.FolderContent{Root: root(found.Root), WorkspaceID: found.WorkspaceID, RelativePath: found.RelativePath,
		Bytes: found.Bytes, SHA256: found.SHA256}, nil
}
