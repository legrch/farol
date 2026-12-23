package settings

import (
	"slices"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/snapshot"
)

// Delta holds the new value of each saved field that changes. A nil or empty
// field is unchanged, so the zero Delta means nothing is to be written.
type Delta struct {
	Revision   *uint64
	Generation *uint64
	Name       *string
	Commands   *authority.Commands
	FilePolicy *authority.FilePolicy
	// Added goes after the saved folders.
	Added   *snapshot.Workspace
	Removed string
	Folders []Folder
	Step    Step
	// DropRuntime withdraws the saved connector runtime, which the caller owns.
	DropRuntime bool
}

// Next is the new value of a field that may be empty. A nil Value clears it.
type Next[T any] struct{ Value *T }

// Folder holds the changed fields of one saved folder.
type Folder struct {
	WorkspaceID        string
	Access             *authority.Access
	ExcludedPaths      *[]string
	GitHistoryApproved *bool
	RootIdentity       *authority.RootIdentity
	GitMetadata        *Next[authority.GitMetadata]
	AccessCheck        *Next[snapshot.AccessCheck]
}

// Step holds the changed fields of the Computer setup step.
type Step struct {
	Configured     *bool
	Reachable      *snapshot.Reachability
	Verified       *Next[snapshot.Verification]
	NeedsAction    *Next[string]
	Unavailable    *Next[string]
	OutcomeUnknown *bool
}

// compare reports what differs between two states. The rules add one folder,
// remove folders or edit them in place; they never reorder them.
func compare(before, after State) Delta {
	a, b := before.Computer, after.Computer
	delta := Delta{
		Revision:   changed(before.Revision, after.Revision),
		Generation: changed(a.Generation, b.Generation),
		Name:       changed(a.Name, b.Name),
		Commands:   changed(a.Commands, b.Commands),
		FilePolicy: changed(a.FilePolicy, b.FilePolicy),
		Step: Step{
			Configured:     changed(before.Step.Configured, after.Step.Configured),
			Reachable:      changed(before.Step.Reachable, after.Step.Reachable),
			Verified:       next(before.Step.Verified, after.Step.Verified, sameVerification),
			NeedsAction:    next(before.Step.NeedsAction, after.Step.NeedsAction, equal[string]),
			Unavailable:    next(before.Step.Unavailable, after.Step.Unavailable, equal[string]),
			OutcomeUnknown: changed(before.Step.OutcomeUnknown, after.Step.OutcomeUnknown),
		},
	}
	switch {
	case len(b.Workspaces) > len(a.Workspaces):
		added := b.Workspaces[len(b.Workspaces)-1]
		delta.Added = &added
	case len(b.Workspaces) < len(a.Workspaces):
		for _, w := range a.Workspaces {
			if find(b, w.WorkspaceID) == nil {
				delta.Removed = w.WorkspaceID
			}
		}
	default:
		for i, w := range b.Workspaces {
			if folder, differs := edited(a.Workspaces[i], w); differs {
				delta.Folders = append(delta.Folders, folder)
			}
		}
	}
	return delta
}

func edited(a, b snapshot.Workspace) (Folder, bool) {
	folder := Folder{
		Access:      changed(a.Access, b.Access),
		GitMetadata: next(a.GitMetadata, b.GitMetadata, equal[authority.GitMetadata]),
		AccessCheck: next(a.AccessCheck, b.AccessCheck, equal[snapshot.AccessCheck]),
	}
	if !slices.Equal(a.ExcludedPaths, b.ExcludedPaths) {
		paths := slices.Clone(b.ExcludedPaths)
		folder.ExcludedPaths = &paths
	}
	// "No" and unstated are different saved values.
	if b.GitHistoryApproved != nil && (a.GitHistoryApproved == nil || *a.GitHistoryApproved != *b.GitHistoryApproved) {
		folder.GitHistoryApproved = b.GitHistoryApproved
	}
	// A rule binds an identity and never removes one.
	if b.RootIdentity != nil && (a.RootIdentity == nil || *a.RootIdentity != *b.RootIdentity) {
		folder.RootIdentity = b.RootIdentity
	}
	differs := folder != Folder{}
	folder.WorkspaceID = b.WorkspaceID
	return folder, differs
}

func changed[T comparable](a, b T) *T {
	if a == b {
		return nil
	}
	return &b
}

func next[T any](a, b *T, same func(T, T) bool) *Next[T] {
	if a == nil && b == nil || a != nil && b != nil && same(*a, *b) {
		return nil
	}
	return &Next[T]{Value: b}
}

func equal[T comparable](a, b T) bool { return a == b }

func sameVerification(a, b snapshot.Verification) bool {
	folders := a.WorkspaceID == nil && b.WorkspaceID == nil ||
		a.WorkspaceID != nil && b.WorkspaceID != nil && *a.WorkspaceID == *b.WorkspaceID
	a.WorkspaceID, b.WorkspaceID = nil, nil
	return folders && a == b
}
