package confinement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
)

type policy struct {
	config     Config
	selection  nativeprocess.SeatbeltSelection
	identities map[string]authority.RootIdentity
}

// environment is the root-scoped environment of the Seatbelt route with the
// host's fixed PATH: explicit values, nothing inherited. Git's system files
// stay unread, as with an installed host runtime there, and HOME grants no
// access by itself.
func (p *policy) environment(write bool) []string {
	s := p.selection
	locks, settings := "0", filepath.Join(s.Home, ".config")
	if write {
		locks = "1"
	}
	if !s.UserGitSettings {
		settings = s.Scratch
	}
	out := []string{"HOME=" + s.Home, "TMPDIR=" + s.Scratch, "XDG_CONFIG_HOME=" + settings, "PATH=" + strings.Join(p.config.System.Path, ":"),
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=" + locks, "LANG=C", "LC_ALL=C"}
	if !s.UserGitSettings {
		out = append(out, "GIT_CONFIG_GLOBAL=/dev/null")
	}
	return append(out, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1")
}

// scope is the effective access to one approved directory.
type scope struct {
	path   string
	access authority.Access
}

// scopesOf is rootScopedScopes of the Seatbelt route. It projects the current
// owner and task authority; a cwd, an argument or a link never makes a grant.
// It refuses every exclusion of a selected workspace and every one that
// overlaps a selected directory: Landlock cannot take a path back from an
// approved directory, so nothing here may leave one out silently.
func scopesOf(s nativeprocess.SeatbeltSelection, write bool) ([]scope, error) {
	participant, approval := s.Snapshot.Participant, s.Snapshot.Approval
	if participant == nil || approval == nil || len(participant.Grant.Workspaces) == 0 || len(participant.Grant.Workspaces) > 64 {
		return nil, refused(fence.Confined)
	}
	known := func(access authority.Access) bool {
		return access == authority.ReadAccess || access == authority.WriteAccess
	}
	seen := map[string]bool{}
	var out []scope
	for _, granted := range participant.Grant.Workspaces {
		if seen[granted.WorkspaceID] || !identifier(granted.WorkspaceID) {
			return nil, refused(fence.Confined)
		}
		seen[granted.WorkspaceID] = true
		var approved authority.ApprovedWorkspace
		matches := 0
		for _, candidate := range approval.Workspaces {
			if candidate.WorkspaceID == granted.WorkspaceID {
				approved = candidate
				matches++
			}
		}
		if matches != 1 || !plain(approved.Root) || !plain(granted.Root) || approved.RootIdentity.Device == "" || approved.RootIdentity.Inode == "" ||
			!within(approved.Root, granted.Root) || granted.Mode != authority.Subtree || len(granted.Paths) != 0 || overlap(granted.Root, s.Scratch) ||
			!known(granted.Access) || !known(approved.Access) {
			return nil, refused(fence.Confined)
		}
		if !approved.ShellVerified {
			return nil, authority.Fail("PROCESS_PREPARATION_WORKSPACE_STALE", "computer-policy")
		}
		// A read-only command narrows every directory, not only its own.
		access := authority.ReadAccess
		if write && granted.Access == authority.WriteAccess && approved.Access == authority.WriteAccess {
			access = authority.WriteAccess
		}
		for _, previous := range out {
			// A missing write right cannot constrain another directory's wider one.
			if previous.access != access && overlap(previous.path, granted.Root) {
				return nil, refused(fence.Confined)
			}
		}
		out = append(out, scope{granted.Root, access})
	}
	for _, exclusion := range slices.Concat(approval.ExcludedPaths, participant.Grant.ExcludedPaths) {
		if !plain(exclusion.Path) || seen[exclusion.WorkspaceID] || slices.ContainsFunc(out, func(s scope) bool { return overlap(exclusion.Path, s.path) }) {
			return nil, refused(fence.Confined)
		}
	}
	return out, nil
}

// compile turns the approval into the plan the kernel enforces, and its digest.
func (p *policy) compile(snapshot port.AccessSnapshot, command nativeprocess.Command) (fence.Plan, string, error) {
	refuse := func() (fence.Plan, string, error) { return fence.Plan{}, "", refused(fence.Confined) }
	s := p.selection
	s.Snapshot = snapshot
	participant, approval, system := snapshot.Participant, snapshot.Approval, p.config.System
	if participant == nil || approval == nil || !validCommand(command) || !validState(s.ProtectedState) ||
		command.Binding.RuntimeID != s.RuntimeID || command.Binding.AdmissionID != participant.Grant.AuthorityID || command.WorkspaceID != s.WorkspaceID ||
		!plain(s.Home) || !privateDirectory(s.Scratch) ||
		s.FilePolicy != authority.RootScopedFiles || participant.Grant.FilePolicy != s.FilePolicy || approval.FilePolicy != s.FilePolicy ||
		// The filter has no form with a network, so an approved one is not
		// silently narrowed either.
		s.Network != authority.NoNetwork || s.Git != nativeprocess.RootScopedGit || s.GitRead != nil || s.GitRuntimeResources != nil || s.HostRuntime != nil ||
		s.ProtectedBundle != nil || !digest(system.Engine.SHA256) || s.MechanismSHA256 != system.Engine.SHA256 {
		return refuse()
	}
	workspace, found := authority.FindApproved(*approval, s.WorkspaceID)
	granted, scoped := authority.FindScope(participant.Grant, s.WorkspaceID)
	if !found || !scoped || workspace.Root != command.Root || !within(granted.Root, command.Cwd) || (s.UserGitSettings && !workspace.GitHistoryApproved) ||
		participant.Grant.ComputerID != approval.ComputerID || participant.Grant.ComputerGeneration != approval.Generation || participant.Grant.OwnerID != approval.OwnerID ||
		participant.Grant.Commands != authority.WorkspaceCommands || approval.Commands != authority.WorkspaceCommands ||
		!slices.Contains(participant.Grant.Capabilities, authority.Shell) || !slices.Contains(approval.Capabilities, authority.Shell) ||
		(command.Write && (granted.Access != authority.WriteAccess || workspace.Access != authority.WriteAccess || participant.MutationOwnership != authority.TaskOwnership)) {
		return refuse()
	}
	executable := fence.Pin{Path: command.Executable, SHA256: command.ExecutableSHA256}
	if !slices.Contains(system.Tools, executable) || !slices.Equal(command.Environment, p.environment(command.Write)) {
		return refuse()
	}
	scopes, err := scopesOf(s, command.Write)
	if err != nil {
		return fence.Plan{}, "", err
	}
	plan := fence.Plan{Executable: executable, Arguments: slices.Clone(command.Args),
		Environment: slices.Clone(command.Environment), Cwd: command.Cwd, System: slices.Clone(system.Trees), Files: slices.Clone(system.Files),
		Shields: []fence.Shield{{Path: s.ProtectedState.Path}, {Path: system.Engine.Path, WriteOnly: true}}, Budget: authority.ProcessExecutionLifetime}
	for _, exclusion := range slices.Concat(approval.ExcludedPaths, participant.Grant.ExcludedPaths) {
		plan.Shields = append(plan.Shields, fence.Shield{Path: exclusion.Path})
	}
	var ok bool
	if plan.Scratch, ok = tree(s.Scratch, s.ScratchIdentity, fence.Private); !ok {
		return refuse()
	}
	for _, scope := range scopes {
		access := fence.Read
		if scope.access == authority.WriteAccess {
			access = fence.Write
		}
		// A directory that was not measured has no object to hold it to. Names
		// are compared without case, as everywhere in the policy.
		root, ok := tree(scope.path, p.identities[scope.path], access)
		if !ok || overlap(scope.path, s.ProtectedState.Path) {
			return refuse()
		}
		plan.Roots = append(plan.Roots, root)
	}
	if s.UserGitSettings {
		for _, name := range []string{".gitconfig", ".config/git/config", ".config/git/ignore", ".config/git/attributes"} {
			plan.Files = append(plan.Files, fence.File{Path: filepath.Join(s.Home, name)})
		}
	}
	encoded, err := json.Marshal(struct {
		Plan  fence.Plan
		Tools []fence.Pin
	}{plan, system.Tools})
	if err != nil {
		return refuse()
	}
	return plan, hexdigest.Of(encoded), nil
}

// matches is the comparison of Seatbelt.matchesPolicy for this route.
func (p *policy) matches(command nativeprocess.Command, snapshot port.AccessSnapshot) bool {
	if snapshot.Participant == nil || snapshot.Approval == nil || command.Confinement == nil {
		return false
	}
	before, after := p.selection.Snapshot.Participant, snapshot.Participant
	if after.ParticipantID != before.ParticipantID || after.Grant.Identity != before.Grant.Identity || after.Grant.AuthorityID != before.Grant.AuthorityID ||
		after.Grant.ComputerID != before.Grant.ComputerID || after.Grant.ComputerGeneration != before.Grant.ComputerGeneration ||
		snapshot.Approval.Generation != p.selection.Snapshot.Approval.Generation || snapshot.Approval.ComputerID != p.selection.Snapshot.Approval.ComputerID {
		return false
	}
	_, digest, err := p.compile(snapshot, command)
	return err == nil && digest == command.Confinement.ProfileSHA256
}

// measured says whether the pinned programs are still the ones on the disk.
func (p *policy) measured(ctx context.Context, tools func(context.Context) ([]fence.Pin, error)) bool {
	now, err := tools(ctx)
	return err == nil && slices.Equal(now, p.config.System.Tools)
}

func tree(path string, identity authority.RootIdentity, access fence.Access) (fence.Tree, bool) {
	device, deviceErr := strconv.ParseUint(identity.Device, 10, 64)
	inode, inodeErr := strconv.ParseUint(identity.Inode, 10, 64)
	return fence.Tree{Path: path, Device: device, Inode: inode, Access: access}, deviceErr == nil && inodeErr == nil && inode != 0
}

func validState(state *nativeprocess.ProtectedBundle) bool {
	if state == nil || !plain(state.Path) {
		return false
	}
	_, ok := tree(state.Path, state.Identity, fence.Read)
	return ok
}

// validCommand keeps the bounds of the Seatbelt route.
func validCommand(c nativeprocess.Command) bool {
	if c.WorkspaceID == "" || !plain(c.Root) || !plain(c.Cwd) || !plain(c.Executable) || !within(c.Root, c.Cwd) || c.RootIdentity.Device == "" || c.RootIdentity.Inode == "" ||
		!digest(c.ExecutableSHA256) || len(c.Args) > 256 || len(c.Environment) > 64 || len(c.Input) > 1024*1024 || c.Binding == nil {
		return false
	}
	for _, id := range []string{c.Binding.RuntimeID, c.Binding.SessionID, c.Binding.ModelID, c.Binding.AdmissionID} {
		if !identifier(id) {
			return false
		}
	}
	total := 0
	for _, value := range slices.Concat(c.Args, c.Environment) {
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return false
		}
		total += len(value)
	}
	return total <= 64*1024
}

func plain(path string) bool {
	return path != "" && path != "/" && len(path) <= 4096 && utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		!strings.ContainsFunc(path, func(r rune) bool { return r < 32 || r == 127 || r == '\\' })
}

// privateDirectory reports a path that can be the directory of one command.
func privateDirectory(path string) bool {
	return plain(path) && strings.HasPrefix(filepath.Base(path), "farol-")
}

func digest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}

func identifier(value string) bool {
	return value != "" && len(value) <= 160 && !strings.ContainsFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r))
	})
}

func within(root, path string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

func overlap(a, b string) bool {
	return authority.ComparableWithin(a, b) || authority.ComparableWithin(b, a)
}
