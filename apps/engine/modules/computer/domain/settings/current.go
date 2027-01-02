package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The invalidations every write of the document goes through. Each answers the
// same document when nothing is stale, which is how a write knows that it was
// given more to save than it was asked for.

// unbound withdraws a Computer verification of a folder without the identity it
// was made for: settings saved before identities existed name one by pathname
// alone, and no consumer may treat that as the folder the owner approved.
func unbound(d *document.Object) *document.Object {
	if d.At("setup.computer.verified") == nil {
		return d
	}
	// Only the binding is read, from the document itself: the label keeps its
	// bytes, and an unrelated unreadable field cannot withdraw a verification.
	id := d.Text("setup.computer.verified.workspaceId")
	state := State{Step: snapshot.Readiness{Verified: &snapshot.Verification{WorkspaceID: &id}}}
	if folder, _ := FolderAt(d.List("computer.workspaces"), id); folder != nil {
		w := snapshot.Workspace{
			WorkspaceID: id,
			Label:       folder.Text("label"),
		}
		if folder.At("rootIdentity") != nil {
			w.RootIdentity = &authority.RootIdentity{}
		}
		state.Computer.Workspaces = []snapshot.Workspace{w}
	}
	step := state.boundStep()
	if step.Verified != nil {
		return d
	}
	return d.With("setup.computer.reachable", string(step.Reachable)).
		With("setup.computer.verified", nil).
		With("setup.computer.needsAction", *step.NeedsAction)
}

// choices is what the owner chose about this computer. A generation move that
// leaves it as it was came from Farol's own file mark or folder check.
func choices(d *document.Object) []byte {
	computer := d.At("computer").Without("generation").Without("pendingEdit")
	workspaces := []any{}
	for _, member := range computer.List("workspaces") {
		workspace, _ := member.(*document.Object)
		workspaces = append(workspaces, workspace.Without("accessCheck"))
	}
	return document.Compact([]any{computer.Without("workspaces"), workspaces})
}

// marks reports a write that records a new unknown file effect.
func marks(before, after *document.Object) bool {
	return !before.Flag("setup.computer.outcomeUnknown") && after.Flag("setup.computer.outcomeUnknown")
}

// Narrows reports a write that only takes access away: a folder, the right to
// write in one, its Git history, or the commands, with what each took with it.
func Narrows(before, after *document.Object) bool {
	commands := after.Text("computer.commands")
	if commands != before.Text("computer.commands") && !FewerCommands(before, after) ||
		after.Get("computer.filePolicy") != before.Get("computer.filePolicy") {
		return false
	}
	kept := after.List("computer.workspaces")
	taken := commands != before.Text("computer.commands") || len(kept) < len(before.List("computer.workspaces"))
	for _, member := range kept {
		workspace, _ := member.(*document.Object)
		held, _ := FolderAt(before.List("computer.workspaces"), workspace.Text("workspaceId"))
		if held == nil || workspace.Text("root") != held.Text("root") ||
			workspace.Flag("gitHistoryApproved") && !held.Flag("gitHistoryApproved") ||
			!document.Same(workspace.Get("excludedPaths"), held.Get("excludedPaths")) {
			return false
		}
		if held.Flag("gitHistoryApproved") && !workspace.Flag("gitHistoryApproved") {
			taken = true
		}
		if access := workspace.Text("access"); access != held.Text("access") {
			if access != "read" {
				return false
			}
			taken = true
		}
	}
	return taken
}

// carried moves the saved connector runtime with a generation the owner did not
// choose: it is what the connector still owes. A new
// file mark moves whatever is saved; after it only a drained runtime moves,
// because a ready one the checks made stale is restarted by their caller.
// Where access is only taken away, an outcome that is not known moves as well:
// it stays on record and does not hold what the owner takes back. So does a
// runtime nothing confirmed to have ended (unstopped): if it read as ready, what
// it does is now not known.
func carried(before, after *document.Object, unstopped bool) (*document.Object, error) {
	runtime := after.At("connectors.secureMcp.runtime")
	connect := after.At("setup.connect")
	drained := runtime.Text("state") == "unreachable" && connect.Text("unavailable") == "CONNECTOR_UPDATE_DRAINED"
	previous := before.Count("computer.generation")
	generation := after.Count("computer.generation")
	taken := (unstopped || Uncertain(before)) && Narrows(before, after)
	if !taken && (!marks(before, after) && !drained || string(choices(before)) != string(choices(after))) ||
		generation == previous || runtime == nil || runtime.Count("computerGeneration") != previous {
		return after, nil
	}
	next := after.With("connectors.secureMcp.runtime.computerGeneration", generation)
	// A Stop that is confirmed later settles an unknown runtime, and no other.
	lost := unstopped && taken && !Uncertain(after)
	if runtime.Text("state") != "ready" || connect.Flag("outcomeUnknown") && !lost {
		return next, nil
	}
	held, err := record(after)
	if err != nil {
		return nil, err
	}
	step := connector.Pending(held)
	if lost {
		needs := "Inspect the connector before deliberately starting it again."
		step.NeedsAction, step.OutcomeUnknown = &needs, true
		next = next.With("connectors.secureMcp.runtime.state", "outcome_unknown")
	}
	return recorded(next, connector.Delta{Connect: &step})
}

// stale withdraws the connector records a generation left behind.
func stale(d *document.Object) (*document.Object, error) {
	held, err := record(d)
	if err != nil {
		return nil, err
	}
	return recorded(d, connector.Invalidate(held))
}

// waiting is the Agent step a change of its evidence leaves behind.
func waiting(d *document.Object, needsAction string, configured bool) *document.Object {
	return d.With("setup.verify", d.At("setup.verify").Without("recovery").
		With("configured", configured).
		With("reachable", "unknown").
		With("verified", nil).
		With("needsAction", needsAction).
		With("unavailable", nil).
		With("outcomeUnknown", false))
}

// agent withdraws an Agent verification the host, its live check or the
// Computer verification no longer supports.
func agent(d *document.Object) *document.Object {
	host := d.At("nativeHosts.codex")
	verification := host.At("agentVerification")
	if verification == nil {
		return d
	}
	workspace, _ := FolderAt(d.List("computer.workspaces"), verification.Text("workspaceId"))
	verified := d.At("setup.computer.verified")
	live := host.At("liveVerification")
	generation := verification.Count("computerGeneration")
	same := func(a, b *document.Object, key string) bool { return a != nil && a.Text(key) == b.Text(key) }
	if host.Text("executableSha256") == verification.Text("executableSha256") &&
		host.Text("schemaSha256") == verification.Text("schemaSha256") &&
		same(live, verification, "executableSha256") && same(live, verification, "schemaSha256") &&
		same(live, verification, "buildId") &&
		d.Count("computer.generation") == generation && workspace != nil &&
		same(verified, verification, "workspaceId") && verified.Count("configRevision") == generation &&
		same(verified, verification, "buildId") &&
		d.Text("setup.computer.reachable") == "reachable" && !d.Flag("setup.computer.outcomeUnknown") {
		return d
	}
	needs := "Run the live Codex host check first."
	if live != nil {
		needs = "Run the native Agent lineage check."
	}
	return waiting(d.With("nativeHosts.codex.agentVerification", nil), needs, live != nil)
}

// source withdraws Task source evidence that no longer matches its host, with
// the route that relied on it. A route already set aside stays.
func source(d *document.Object) *document.Object {
	host := d.At("nativeHosts.codex")
	held := host.At("taskSource")
	if held == nil {
		return d
	}
	local, mine := host.At("localVerification"), held.At("localVerification")
	bound := held.Count("hostGeneration") == d.Count("nativeHosts.generation") && local != nil &&
		local.Text("executableSha256") == host.Text("executableSha256") &&
		local.Text("schemaSha256") == host.Text("schemaSha256")
	for _, key := range []string{"executableSha256", "schemaSha256", "buildId", "verifiedAt"} {
		bound = bound && mine.Text(key) == local.Text(key)
	}
	for _, side := range []string{"evidence.handoff", "evidence.followup"} {
		witness := held.At(side)
		bound = bound && witness.Text("executablePath") == host.Text("executablePath") &&
			witness.Text("executableSha256") == host.Text("executableSha256") &&
			witness.Text("baseSchemaSha256") == host.Text("schemaSha256")
	}
	handoff := held.At("evidence.handoff")
	if bound && (handoff.Text("status") != "supported" || handoff.Text("contract.version") == host.Text("version")) {
		return d
	}
	generation := d.Count("nativeHosts.generation")
	if held.Count("hostGeneration") == generation {
		generation++
	}
	next := d.With("nativeHosts.generation", generation).With("nativeHosts.codex.taskSource", nil)
	if relying(d) {
		next = next.With("nativeHosts.taskRoute", nil)
	}
	return next
}

// Floored keeps a Task source withdrawn that could not be saved as withdrawn.
// floor is the host generation that withdrew it, and zero holds nothing.
func Floored(d *document.Object, floor uint64) *document.Object {
	if floor == 0 {
		return d
	}
	host := d.At("nativeHosts.codex")
	generation := d.Count("nativeHosts.generation")
	if host.At("taskSource") == nil && d.At("nativeHosts.taskRoute") == nil && generation >= floor {
		return d
	}
	next := d.With("nativeHosts.generation", max(generation, floor)).With("nativeHosts.taskRoute", nil)
	if host != nil {
		next = next.With("nativeHosts.codex.taskSource", nil)
	}
	return next
}

// Approval is what a document approves, apart from when it is read.
func Approval(d *document.Object) (authority.Approval, error) {
	state, err := Read(d)
	if err != nil {
		return authority.Approval{}, err
	}
	return policy(state), nil
}

// Publishable is what a document approves at this moment, for its publication.
func Publishable(d *document.Object, now time.Time) (approval.Derived, error) {
	computer, step, err := saved(d)
	if err != nil {
		return approval.Derived{}, err
	}
	return approval.Derive(computer, step, now), nil
}

// SameApproval reports that two documents publish one approval. A Git history
// choice that was never stated is published without the field, so stating "no"
// is a change of the published approval although it grants nothing.
func SameApproval(a, b *document.Object) (bool, error) {
	before, err := Approval(a)
	if err != nil {
		return false, err
	}
	after, err := Approval(b)
	if err != nil || !authority.SameApprovalPolicy(before, after) {
		return false, err
	}
	for _, workspace := range before.Workspaces {
		x, _ := FolderAt(a.List("computer.workspaces"), workspace.WorkspaceID)
		y, _ := FolderAt(b.List("computer.workspaces"), workspace.WorkspaceID)
		_, stated := x.Member("gitHistoryApproved")
		if _, also := y.Member("gitHistoryApproved"); stated != also {
			return false, nil
		}
	}
	return true, nil
}

// Covers reports that a publication of document a gives at least what one of
// document b does: the approval, and to Task the route with what it stands on.
func Covers(a, b *document.Object) bool {
	wide, err := Approval(a)
	if err != nil {
		return false
	}
	narrow, err := Approval(b)
	return err == nil && authority.Covers(wide, narrow) && routed(a, b)
}

// routed reports that a stands behind the Task route of b. Task takes nothing
// from a publication without one, and takes no other route for this one; the
// folder's verification and its read it takes only while each stands.
func routed(a, b *document.Object) bool {
	if b.At("nativeHosts.taskRoute") == nil {
		return true
	}
	if !document.Same(a.Get("nativeHosts.taskRoute"), b.Get("nativeHosts.taskRoute")) {
		return false
	}
	folder := b.Text("setup.computer.verified.workspaceId")
	reads := func(d *document.Object) bool {
		return d.Text("setup.computer.reachable") == "reachable" && !d.Flag("setup.computer.outcomeUnknown")
	}
	return (folder == "" || a.Text("setup.computer.verified.workspaceId") == folder) && (!reads(b) || reads(a))
}

// Marked advances the generation when recording an unknown file effect changes
// the approval: the mark may take Shell away, and a changed approval may not be
// published twice under one generation.
func Marked(before, marked *document.Object) (*document.Object, error) {
	same, err := SameApproval(before, marked)
	if err != nil || same {
		return marked, err
	}
	state, err := Read(marked)
	if err != nil {
		return nil, err
	}
	next := carryChecks(state.Computer, before.Count("computer.generation"))
	// The transition preserves order. Patch by position so even repeated IDs
	// keep their own evidence, including absent and explicitly null checks.
	workspaces := marked.List("computer.workspaces")
	for i, w := range next.Workspaces {
		if w.AccessCheck != state.Computer.Workspaces[i].AccessCheck {
			workspace := workspaces[i].(*document.Object)
			workspaces[i] = workspace.With("accessCheck.computerGeneration", w.AccessCheck.ComputerGeneration)
		}
	}
	return marked.With("computer.generation", next.Generation).With("computer.workspaces", workspaces), nil
}
