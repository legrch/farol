package reduction

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	return document.Parse(settings.Lowered(r.Before, r.Lowered, next))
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

// ReduceCommands compares the request with the writer's current document.
// A stale withdrawal can never become a grant or invalidate saved checks.
func ReduceCommands(change settings.Change) settings.Change {
	return func(saved *document.Object) (*document.Object, error) {
		next, err := change(saved)
		if err != nil || settings.FewerCommands(saved, next) {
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
func CommandConsent(change settings.Change, withdrawal bool, generation *uint64) settings.Change {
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

// Stays names the one grant that the saved folder would still give. A
// reduction of anything else leaves the window's general message in place.
func (r Reduction) Stays(saved *document.Object) (allowed, id, label string) {
	if r.Before == nil || r.Lowered == nil || saved == nil {
		return "", "", ""
	}
	before, after := r.Before, r.Lowered
	if settings.FewerCommands(before, after) || before.Text("computer.filePolicy") != after.Text("computer.filePolicy") ||
		!document.Same(before.At("nativeHosts"), after.At("nativeHosts")) {
		return "", "", ""
	}
	for _, member := range before.List("computer.workspaces") {
		was, ok := member.(*document.Object)
		if !ok {
			return "", "", ""
		}
		key := was.Text("workspaceId")
		left, _ := settings.FolderAt(after.List("computer.workspaces"), key)
		current, _ := settings.FolderAt(saved.List("computer.workspaces"), key)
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
