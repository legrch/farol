package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// FewerCommands reports that the owner's choice of the commands in after is less
// than the one in before, whatever the folder checks make of either.
func FewerCommands(before, after *document.Object) bool {
	previous, next := authority.Commands(before.Text("computer.commands")), authority.Commands(after.Text("computer.commands"))
	return next.Reduces(previous)
}

// Lowered is next without what lowered takes away from before: a folder, the
// writing in one, its Git history, a path of one, the commands, the file policy,
// the chosen Codex and the Task route. What next has that before had not stays.
// So a reduction that is not saved is still told apart after another change was.
func Lowered(before, lowered, next *document.Object) *document.Object {
	folders := []any{}
	for _, member := range next.List("computer.workspaces") {
		folder, _ := member.(*document.Object)
		had, _ := FolderAt(before.List("computer.workspaces"), folder.Text("workspaceId"))
		left, _ := FolderAt(lowered.List("computer.workspaces"), folder.Text("workspaceId"))
		switch {
		case had != nil && left == nil:
			continue
		case had != nil:
			folder = lessened(had, left, folder)
		}
		folders = append(folders, folder)
	}
	out := next.With("computer.workspaces", folders)
	if FewerCommands(before, lowered) && FewerCommands(next, lowered) {
		out = out.With("computer.commands", lowered.Text("computer.commands"))
	}
	// Only the policy of the approved roots gives more than another one.
	wide := string(authority.RootScopedFiles)
	if policy, held := lowered.At("computer").Member("filePolicy"); before.Text("computer.filePolicy") == wide && lowered.Text("computer.filePolicy") != wide {
		if held {
			out = out.With("computer.filePolicy", policy)
		} else {
			out = out.Without("computer.filePolicy")
		}
	}
	// The owner chose a file. What it holds is found by a check, also after an
	// update of Codex.
	had, now := before.At("nativeHosts.codex"), out.At("nativeHosts.codex")
	if had != nil && now != nil && lowered.At("nativeHosts.codex") == nil && had.Text("executablePath") == now.Text("executablePath") {
		out, _ = ClearHost(out)
	}
	route := before.At("nativeHosts.taskRoute")
	if route != nil && !sameRoute(lowered.At("nativeHosts.taskRoute"), route) && sameRoute(out.At("nativeHosts.taskRoute"), route) {
		out = out.With("nativeHosts.taskRoute", nil)
	}
	return unbound(out)
}

// sameRoute reports the same approval of a Task route. The host generation in it
// is no part of that: a check of the chosen Codex writes it anew.
func sameRoute(a, b *document.Object) bool {
	return a != nil && b != nil && document.Same(a.Without("hostGeneration"), b.Without("hostGeneration"))
}

// lessened is the folder without what left no longer gives of what had gave.
func lessened(had, left, folder *document.Object) *document.Object {
	if had.Text("access") == "write" && left.Text("access") == "read" {
		folder = folder.With("access", "read")
	}
	if had.Flag("gitHistoryApproved") && !left.Flag("gitHistoryApproved") && folder.Flag("gitHistoryApproved") {
		folder = folder.With("gitHistoryApproved", false)
	}
	before, excluded := had.List("excludedPaths"), folder.List("excludedPaths")
	for _, path := range left.List("excludedPaths") {
		if !slices.Contains(before, path) && !slices.Contains(excluded, path) {
			excluded = append(excluded, path)
		}
	}
	return folder.With("excludedPaths", excluded)
}

// TakesAway reports a candidate that takes something away, whatever else it
// gives: of the approval, of the commands the owner chose, or the chosen Codex.
// The same document takes nothing, also where its exclusions are more than one
// narrowing holds, so that no comparison of approvals says so.
func TakesAway(before, candidate *document.Object) bool {
	if document.Same(before, candidate) {
		return false
	}
	forgets := before.At("nativeHosts.codex") != nil && candidate.At("nativeHosts.codex") == nil
	return forgets || FewerCommands(before, candidate) || !Covers(candidate, before)
}
