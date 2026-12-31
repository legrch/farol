package authority

import (
	"slices"
	"time"
)

func AuthorizeIdentity(p Participant, identity Identity) error {
	if p.Grant.OwnerID != identity.OwnerID {
		return fail("AUTHORITY_OWNER_MISMATCH", TaskGrantSource)
	}
	if p.Grant.SessionID != identity.SessionID || p.Grant.TaskID != identity.TaskID || p.Grant.TaskEpoch != identity.TaskEpoch {
		return fail("AUTHORITY_TASK_MISMATCH", TaskGrantSource)
	}
	return nil
}
func authorizePolicy(policy Policy, action Action, now time.Time, source string) error {
	if !policy.FilePolicy.Valid() {
		return Fail("AUTHORITY_INFLATION_DENIED", source)
	}
	if now.After(policy.ExpiresAt) {
		return Fail("AUTHORITY_EXPIRED", source)
	}
	op := action.Operation
	if op.Kind == NetworkUse {
		if policy.Network == ApprovedNetwork && policy.Commands == FullCommands {
			return nil
		}
		return Fail("AUTHORITY_NETWORK_DENIED", source)
	}
	if !capabilitiesInclude(policy.Capabilities, []Capability{op.Kind}) {
		return Fail("AUTHORITY_CAPABILITY_DENIED", source)
	}
	if (op.Kind == Verify && !policy.Commands.Includes(VerificationCommands)) || (op.Kind == Shell && !policy.Commands.Includes(WorkspaceCommands)) {
		return Fail("AUTHORITY_COMMAND_DENIED", source)
	}
	if op.Kind == Shell && policy.Commands == FullCommands {
		return nil
	}
	if _, denied := deniedBy(policy.ExcludedPaths, op); denied {
		return excluded(source)
	}
	for _, scope := range policy.Workspaces {
		if scope.WorkspaceID == op.WorkspaceID && containsPath(scope, op.Path) && (!(op.Kind == Write || (op.Kind == Shell && op.Write)) || scope.Access == WriteAccess) {
			return nil
		}
	}
	return Fail("AUTHORITY_PATH_DENIED", source)
}
func AuthorizeTask(p Participant, action Action, now time.Time) error {
	if err := AuthorizeIdentity(p, action.Identity); err != nil {
		return err
	}
	op := action.Operation
	fullShell := op.Kind == Shell && p.Grant.Commands == FullCommands
	if (op.Kind == Write || fullShell || op.Kind == Shell && op.Write) && p.MutationOwnership != TaskOwnership {
		return Fail("AUTHORITY_MUTATION_OWNERSHIP_DENIED", "role")
	}
	if op.Kind != NetworkUse && !fullShell {
		if exclusion, denied := deniedBy(p.Grant.ExcludedPaths, op); denied {
			return excluded(DenialSource(exclusion.RestrictionSource))
		}
	}
	err := authorizePolicy(p.Grant.Policy, action, now, "task-grant")
	if failure, ok := err.(*Failure); ok && failure.Code == "AUTHORITY_PATH_DENIED" && op.Kind != NetworkUse {
		if scope, found := FindScope(p.Grant, op.WorkspaceID); found {
			return Fail(failure.Code, DenialSource(scope.RestrictionSource))
		}
	}
	return err
}
func AuthorizeComputer(p Participant, a Approval, action Action, now time.Time) error {
	if err := AuthorizeTask(p, action, now); err != nil {
		return err
	}
	if a.OwnerID != p.Grant.OwnerID {
		return Fail("AUTHORITY_OWNER_MISMATCH", "computer-policy")
	}
	if a.ComputerID != p.Grant.ComputerID || a.Generation != p.Grant.ComputerGeneration || !a.FilePolicy.Valid() || a.FilePolicy != p.Grant.FilePolicy {
		return Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	if action.Operation.Kind == Shell && (p.Grant.Commands == FullCommands) != (a.Commands == FullCommands) {
		return Fail("AUTHORITY_COMMAND_DENIED", "computer-policy")
	}
	return authorizePolicy(approvalPolicy(a), action, now, "computer-policy")
}
func AuthorizeNativeHost(p Participant, host NativeHost, action Action, now time.Time) error {
	if err := AuthorizeTask(p, action, now); err != nil {
		return err
	}
	if host.OwnerID != action.OwnerID {
		return Fail("AUTHORITY_OWNER_MISMATCH", "native-host")
	}
	if host.TaskID != action.TaskID || host.TaskEpoch != action.TaskEpoch {
		return Fail("AUTHORITY_TASK_MISMATCH", "native-host")
	}
	if action.Operation.Kind == Shell && (p.Grant.Commands == FullCommands) != (host.Commands == FullCommands) {
		return Fail("AUTHORITY_COMMAND_DENIED", "native-host")
	}
	if !host.FilePolicy.Valid() || host.FilePolicy != p.Grant.FilePolicy {
		return Fail("AUTHORITY_COMPUTER_MISMATCH", "native-host")
	}
	return authorizePolicy(host.Policy, action, now, "native-host")
}

// FullShell reports whether this approval covers commands outside a workspace.
// A full shell still needs a live participant with mutation ownership.
func (a Approval) FullShell() bool {
	return a.Commands == FullCommands && a.Commands.ValidNetwork(a.Network) &&
		slices.Contains(a.Capabilities, Shell) && slices.Contains(a.Capabilities, Read)
}

// AgentAccess describes the whole folder that a coding route can cover: the
// approved folder, or under a full shell a folder inside it. Containment is by
// name only; the asker proves the folder physically.
// A path restriction cannot be enforced by the current provider sandbox.
// Stored is another fact: the participant may be told what is stored of work
// there, which executes nothing and so asks for no command mode, history, shell,
// network or write.
type AgentAccess struct {
	Commands                Commands
	Access                  Access
	ShellVerified, Excluded bool
	Stored                  bool
}

func (d AgentAccess) Allowed() bool {
	return d.ShellVerified && (d.Access == ReadAccess || d.Access == WriteAccess) && !d.Excluded
}

func AgentWork(p Participant, a Approval, id, root string, now time.Time) AgentAccess {
	g := p.Grant
	out := AgentAccess{Commands: g.Commands}
	for _, paths := range [][]Exclusion{a.ExcludedPaths, g.ExcludedPaths} {
		for _, x := range paths {
			if x.WorkspaceID == id || ComparableWithin(root, x.Path) || ComparableWithin(x.Path, root) {
				out.Excluded = true
			}
		}
	}
	// This provider can read outside its writer. Only a full shell covers
	// that access, and even it cannot preserve a separate folder exclusion.
	full := a.FullShell() && g.Commands == FullCommands && g.Commands.ValidNetwork(g.Network) &&
		len(a.ExcludedPaths) == 0 && len(g.ExcludedPaths) == 0 &&
		p.MutationOwnership == TaskOwnership && slices.Contains(g.Capabilities, Shell)
	w, scope, ok := agentFolder(p, a, id, root, now)
	if !ok {
		return out
	}
	has := func(kind Capability) bool {
		return slices.Contains(g.Capabilities, kind) && slices.Contains(a.Capabilities, kind)
	}
	out.Stored = has(Read) && !out.Excluded && Within(w.Root, root)
	// The full shell is the consent for a folder inside the approved one and for
	// its history. Without it only the approved folder itself, as a repository.
	repository := w.Root == root && (w.GitHistoryApproved || a.Commands == NoCommands && g.Commands == NoCommands) &&
		w.GitMetadata != nil && w.GitMetadata.CommonDirectory != ""
	if !repository && !(full && Within(w.Root, root)) {
		return out
	}
	if has(Read) {
		out.Access = ReadAccess
		if (w.GitHistoryApproved || full) && scope.Access == WriteAccess && p.MutationOwnership == TaskOwnership && has(Write) {
			out.Access = WriteAccess
		}
	}
	out.ShellVerified = full
	return out
}

// agentFolder is what both facts of AgentWork stand on: the approved folder, the
// participant's scope of the whole of it, a canonical root, and an approval and a
// grant of one owner and computer that are both current.
func agentFolder(p Participant, a Approval, id, root string, now time.Time) (ApprovedWorkspace, Scope, bool) {
	g := p.Grant
	w, ok := FindApproved(a, id)
	scope, found := FindScope(g, id)
	held := ok && found && scope.Root == w.Root && accessIncludes(w.Access, scope.Access) && scope.Mode == Subtree && len(scope.Paths) == 0 && CanonicalPath(root) &&
		now.Before(a.ExpiresAt) && now.Before(g.ExpiresAt) && g.OwnerID != "" && g.OwnerID == a.OwnerID && g.ComputerID != "" && g.ComputerID == a.ComputerID &&
		a.Generation != 0 && g.ComputerGeneration == a.Generation && g.FilePolicy.Valid() && g.FilePolicy == a.FilePolicy
	return w, scope, held
}
