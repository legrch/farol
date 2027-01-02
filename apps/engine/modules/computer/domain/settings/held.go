package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// HeldAccess is what the owner took away while the saved settings may still
// grant it.
type HeldAccess struct {
	// Reductions are what he took away, one for each such change.
	Reductions []Reduction
	// Unknown says that something is held and nobody can say what.
	Unknown bool
}

// Reduction is one change that takes something away: the document it was asked
// over, and that document as he lowered it. What it takes is the difference, and
// nothing else of either document counts. It has no Lowered where nobody knows
// what was taken, and no Before where the loss is not what the owner chose, such
// as a check that a rename ends: then the whole of Lowered is compared.
type Reduction struct {
	Before  *document.Object
	Lowered *document.Object
}

// Over is next without what the reduction takes away.
func (r Reduction) Over(next *document.Object) (*document.Object, error) {
	return document.Parse(lowered(r.Before, r.Lowered, next))
}

// None reports that nothing is held.
func (h HeldAccess) None() bool {
	return !h.Unknown && len(h.Reductions) == 0
}

// Same reports that both hold the same, in whatever order.
func (h HeldAccess) Same(other HeldAccess) bool {
	within := func(all, some []Reduction) bool {
		return !slices.ContainsFunc(some, func(one Reduction) bool {
			return !slices.ContainsFunc(all, func(other Reduction) bool { return other.Same(one) })
		})
	}
	return h.Unknown == other.Unknown && within(h.Reductions, other.Reductions) && within(other.Reductions, h.Reductions)
}

// fewerCommands reports that the owner's choice of the commands in after is less
// than the one in before, whatever the folder checks make of either.
func fewerCommands(before, after *document.Object) bool {
	previous, next := authority.Commands(before.Text("computer.commands")), authority.Commands(after.Text("computer.commands"))
	return next.Reduces(previous)
}

// ReduceCommands compares the request with the writer's current document.
// A stale withdrawal can never become a grant or invalidate saved checks.
func ReduceCommands(change Change) Change {
	return func(saved *document.Object) (*document.Object, error) {
		next, err := change(saved)
		if err != nil || fewerCommands(saved, next) {
			return next, err
		}
		if next.Text("computer.commands") != saved.Text("computer.commands") {
			return nil, domain.ErrAuthorityMoved
		}
		return saved, nil
	}
}

// CommandConsent runs under the settings writer. Only an explicit withdrawal
// advances consent. Reconstructing a hold after restart must never advance it.
func CommandConsent(change Change, withdrawal bool, generation *uint64) Change {
	if withdrawal {
		change = ReduceCommands(change)
	}
	return func(saved *document.Object) (*document.Object, error) {
		current := saved.Count("computer.commandGeneration")
		if !withdrawal && (generation == nil || *generation != current) {
			return nil, domain.ErrAuthorityMoved
		}
		next, err := change(saved)
		if err != nil || !withdrawal || next == saved && saved.Text("computer.commands") != "none" {
			return next, err
		}
		// Off supersedes even a grant that has not reached the writer yet.
		return next.With("computer.commandGeneration", current+1).With("revision", saved.Count("revision")+1), nil
	}
}

// lowered is next without what lowered takes away from before: a folder, the
// writing in one, its Git history, a path of one, the commands, the file policy,
// the chosen Codex and the Task route. What next has that before had not stays.
// So a reduction that is not saved is still told apart after another change was.
func lowered(before, lowered, next *document.Object) *document.Object {
	folders := []any{}
	for _, member := range next.List("computer.workspaces") {
		folder, _ := member.(*document.Object)
		had, _ := folderAt(before.List("computer.workspaces"), folder.Text("workspaceId"))
		left, _ := folderAt(lowered.List("computer.workspaces"), folder.Text("workspaceId"))
		switch {
		case had != nil && left == nil:
			continue
		case had != nil:
			folder = lessened(had, left, folder)
		}
		folders = append(folders, folder)
	}
	out := next.With("computer.workspaces", folders)
	if fewerCommands(before, lowered) && fewerCommands(next, lowered) {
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

// Stays names the one grant that the saved folder would still give. A
// reduction of anything else leaves the window's general message in place.
func (r Reduction) Stays(saved *document.Object) (allowed, id, label string) {
	if r.Before == nil || r.Lowered == nil || saved == nil {
		return "", "", ""
	}
	before, after := r.Before, r.Lowered
	if fewerCommands(before, after) || before.Text("computer.filePolicy") != after.Text("computer.filePolicy") ||
		!document.Same(before.At("nativeHosts"), after.At("nativeHosts")) {
		return "", "", ""
	}
	for _, member := range before.List("computer.workspaces") {
		was, ok := member.(*document.Object)
		if !ok {
			return "", "", ""
		}
		key := was.Text("workspaceId")
		left, _ := folderAt(after.List("computer.workspaces"), key)
		current, _ := folderAt(saved.List("computer.workspaces"), key)
		if current == nil {
			continue
		}
		if left != nil && !document.Same(was.Get("excludedPaths"), left.Get("excludedPaths")) {
			return "", "", ""
		}
		switch {
		case left == nil:
			allowed = "folder"
		case was.Text("access") == "write" && left.Text("access") == "read" && current.Text("access") == "write":
			allowed = "writing"
		case was.Flag("gitHistoryApproved") && !left.Flag("gitHistoryApproved"):
			return "", "", ""
		default:
			continue
		}
		if id != "" {
			return "", "", ""
		}
		id, label = key, current.Text("label")
	}
	return allowed, id, label
}
