package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

const seatbeltExecutable = "/usr/bin/sandbox-exec"

// ConfinementBinding participates in the original command's reservation digest.
// It is a mechanism binding, never admission, renewal or native evidence.
type ConfinementBinding struct{ ProfileSHA256, MechanismSHA256 string }
type ExecutablePin struct{ Path, SHA256 string }

// ProtectedBundle binds the exact canonical application directory, not its bytes.
// Constructors freeze a value copy. Protection grants no read, exec or PATH access;
// authenticated package metadata must separately attest dependency bytes.
type ProtectedBundle struct {
	Path     string
	Identity authority.RootIdentity
}

func cloneProtectedBundle(bundle *ProtectedBundle) *ProtectedBundle {
	if bundle == nil {
		return nil
	}
	copy := *bundle
	return &copy
}
func sameProtectedBundle(a, b *ProtectedBundle) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func validProtectedBundle(bundle *ProtectedBundle) bool {
	if bundle == nil {
		return true
	}
	if !absolutePolicyPath(bundle.Path) {
		return false
	}
	for _, value := range []string{bundle.Identity.Device, bundle.Identity.Inode} {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != value {
			return false
		}
	}
	return bundle.Identity.Inode != "0"
}

type GitPolicy string

// RootScopedGit uses the already approved roots, including explicitly granted
// external metadata/config roots. It never infers a grant from a .git file.
const RootScopedGit GitPolicy = "approved-roots"

const (
	DenyGit      GitPolicy = "deny"
	WorkspaceGit GitPolicy = "workspace"
)

// SeatbeltSelection is trusted composition input from the SAME selected lease's
// coherent snapshot, never a tool/request DTO. Legacy mode selects one subtree.
// Root-scoped mode intersects explicit approved/task roots and network authority.
// Compilation remains distinct from native enforcement and live qualification.
// Scratch is a root-owned, operation-private directory, not another workspace.
type SeatbeltSelection struct {
	Login Login `json:",omitzero"`
	// Explicit owner-selected composition semantics; never copied from an MCP request.
	FilePolicy                                             authority.FilePolicy
	Snapshot                                               port.AccessSnapshot
	RuntimeID, WorkspaceID, Home, Scratch, MechanismSHA256 string
	ScratchIdentity                                        authority.RootIdentity
	Executables                                            []ExecutablePin
	// ProtectedImages are measured and write-protected without read/exec grants.
	ProtectedImages []ExecutablePin
	ProtectedBundle *ProtectedBundle `json:",omitempty"`
	// ProtectedState is a qualified denial-only Computer state directory.
	ProtectedState *ProtectedBundle `json:",omitempty"`
	// Measured mount boundaries only restrict existing roots; they never grant access.
	MountDenials        []string `json:",omitempty"`
	RootVolumeOnly      bool     `json:",omitempty"`
	Network             authority.Network
	Git                 GitPolicy
	GitRead             *GitReadSelection
	GitRuntimeResources *GitRuntimeResources `json:",omitempty"`
	HostRuntime         *HostRuntimePlan     `json:",omitempty"`
	// Exact owner-approved read-only Git configuration literals, never HOME access.
	UserGitSettings bool `json:",omitempty"`
}

// Seatbelt builds the actual restrictive launch. The injected existing native
// Qualification must independently qualify the wrapped invocation, including
// kernel policy inheritance, aliases/links and executable continuity. There is
// no default producer of that evidence and no positive native claim from this
// compiler. Qualification never issues or extends a TaskGrant/execution lease.
type Seatbelt struct {
	selection     SeatbeltSelection
	qualification Qualification
}
type confinedLaunch struct {
	command             Command
	pins                []ExecutablePin
	roots               []rootScopeBinding
	gitDirectories      []gitReadDirectory
	scratch             string
	scratchIdentity     authority.RootIdentity
	protectedBundle     *ProtectedBundle
	protectedState      *ProtectedBundle
	qualification       Qualification
	gitRuntimeResources *GitRuntimeResources
	hostRuntime         *HostRuntimePlan
}

func NewSeatbelt(selection SeatbeltSelection, qualification Qualification) (*Seatbelt, error) {
	if qualification == nil || !validSelection(selection) {
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	if _, nested := qualification.(*Seatbelt); nested {
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	p := *selection.Snapshot.Participant
	p.Grant = p.Grant.Clone()
	a := *selection.Snapshot.Approval
	a.Workspaces = append([]authority.ApprovedWorkspace(nil), a.Workspaces...)
	for i := range a.Workspaces {
		if a.Workspaces[i].GitMetadata != nil {
			git := *a.Workspaces[i].GitMetadata
			a.Workspaces[i].GitMetadata = &git
		}
	}
	a.ExcludedPaths = append([]authority.Exclusion(nil), a.ExcludedPaths...)
	a.Capabilities = append([]authority.Capability(nil), a.Capabilities...)
	selection.Snapshot = port.AccessSnapshot{Participant: &p, Approval: &a}
	selection.Executables = append([]ExecutablePin(nil), selection.Executables...)
	selection.ProtectedImages = append([]ExecutablePin(nil), selection.ProtectedImages...)
	selection.ProtectedBundle = cloneProtectedBundle(selection.ProtectedBundle)
	selection.ProtectedState = cloneProtectedBundle(selection.ProtectedState)
	selection.MountDenials = slices.Clone(selection.MountDenials)
	selection.GitRuntimeResources = cloneGitRuntime(selection.GitRuntimeResources)
	selection.HostRuntime = cloneHostRuntime(selection.HostRuntime)
	if selection.GitRead != nil {
		binding := *selection.GitRead
		selection.GitRead = &binding
	}
	return &Seatbelt{selection: selection, qualification: qualification}, nil
}

func (s *Seatbelt) bind(command Command) (Command, error) {
	plan, err := compileSeatbelt(s.selection, command)
	if err != nil {
		return Command{}, err
	}
	wrapped := copyCommand(command)
	wrapped.Executable, wrapped.ExecutableSHA256 = seatbeltExecutable, s.selection.MechanismSHA256
	wrapped.Args = append(append(append([]string(nil), plan.arguments...), command.Executable), command.Args...)
	if !validWrappedCommand(wrapped) {
		return Command{}, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	binding := ConfinementBinding{ProfileSHA256: plan.digest, MechanismSHA256: s.selection.MechanismSHA256}
	if command.Confinement != nil && *command.Confinement != binding {
		return Command{}, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	command = copyCommand(command)
	command.Confinement = &binding
	return command, nil
}

func selectedLaunch(qualification Qualification, command Command) (*confinedLaunch, error) {
	selected, ok := qualification.(*Seatbelt)
	if !ok || selected == nil || selected.qualification == nil {
		// A nil-returning Qualify callback alone cannot reach plain os/exec.
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	bound, err := selected.bind(command)
	if err != nil || command.Binding == nil || command.Confinement == nil || *command.Confinement != *bound.Confinement {
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	plan, err := compileSeatbelt(selected.selection, command)
	if err != nil {
		return nil, err
	}
	wrapped := copyCommand(command)
	wrapped.Executable = seatbeltExecutable
	wrapped.ExecutableSHA256 = selected.selection.MechanismSHA256
	wrapped.Args = append(append([]string(nil), plan.arguments...), command.Executable)
	wrapped.Args = append(wrapped.Args, command.Args...)
	if !validWrappedCommand(wrapped) {
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	return &confinedLaunch{command: wrapped, pins: slices.Concat([]ExecutablePin{{seatbeltExecutable, selected.selection.MechanismSHA256}}, selected.selection.Executables, selected.selection.ProtectedImages),
		gitRuntimeResources: cloneGitRuntime(selected.selection.GitRuntimeResources), hostRuntime: cloneHostRuntime(selected.selection.HostRuntime), protectedBundle: cloneProtectedBundle(selected.selection.ProtectedBundle), protectedState: cloneProtectedBundle(selected.selection.ProtectedState), roots: append([]rootScopeBinding(nil), plan.roots...), gitDirectories: append([]gitReadDirectory(nil), plan.gitDirectories...), scratch: selected.selection.Scratch, scratchIdentity: selected.selection.ScratchIdentity, qualification: selected.qualification}, nil
}

// Qualify delegates the exact wrapped invocation to the existing evidence port.
// Native Start uses selectedLaunch then calls that port once after preflight.
func (s *Seatbelt) Qualify(ctx context.Context, command Command) error {
	launch, err := selectedLaunch(s, command)
	if err != nil || ctx == nil || ctx.Err() != nil {
		return &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	return launch.qualification.Qualify(ctx, copyCommand(launch.command))
}

func absolutePolicyPath(path string) bool {
	if len(path) == 0 || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return false
	}
	for _, r := range path {
		if r < 32 || r == 127 || r == 92 {
			return false
		}
	}
	return true
}
func digestValue(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}
func insidePolicy(root, path string) bool { return path == root || strings.HasPrefix(path, root+"/") }
func comparableOverlap(a, b string) bool {
	return authority.ComparableWithin(a, b) || authority.ComparableWithin(b, a)
}

// Agent stores (.codex/.claude) follow ordinary owner/task scopes, including
// separate read/write and shell permission and explicit exclusions.
var credentialStores = []string{".env", ".ssh", ".aws", ".gnupg", ".git-credentials", ".netrc", ".pypirc", ".config/gh/hosts.yml", ".docker/config.json", ".kube/config", "Library/Keychains"}

// Repository copies follow ordinary scope; this store is protected only at HOME.
var homeOnlyCredentialStores = []string{".npmrc"}

func protectedPath(path, home string) bool {
	for _, store := range slices.Concat(credentialStores, homeOnlyCredentialStores) {
		if authority.ComparableWithin(filepath.Join(home, store), path) {
			return true
		}
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i := range parts {
		for _, store := range credentialStores {
			if authority.ComparableWithin("/"+store, "/"+strings.Join(parts[i:], "/")) {
				return true
			}
		}
		if strings.HasPrefix(strings.ToLower(parts[i]), ".env.") {
			return true
		}
	}
	return false
}

// A finite deny list cannot qualify broad owner HOME access. Refuse a scope
// covering HOME, or overlapping an exact known private store, before sealing.
// ComparableWithin is denial-only; ordinary HOME/code/project grants stay exact.
func protectedScope(root, home string) bool {
	if authority.ComparableWithin(root, home) || protectedPath(root, home) {
		return true
	}
	for _, store := range slices.Concat(credentialStores, homeOnlyCredentialStores) {
		if comparableOverlap(root, filepath.Join(home, store)) {
			return true
		}
	}
	return false
}

func validSelection(s SeatbeltSelection) bool {
	if s.HostRuntime != nil && (!s.HostRuntime.valid() || s.GitRuntimeResources != nil || s.FilePolicy != authority.RootScopedFiles) {
		return false
	}
	if s.UserGitSettings {
		if s.FilePolicy != authority.RootScopedFiles || s.Git != RootScopedGit || s.Snapshot.Approval == nil {
			return false
		}
		workspace, ok := authority.FindApproved(*s.Snapshot.Approval, s.WorkspaceID)
		if !ok || !workspace.GitHistoryApproved {
			return false
		}
	}
	if !validGitRuntime(s.GitRuntimeResources, s.Executables) || (s.GitRuntimeResources != nil && (s.FilePolicy != authority.RootScopedFiles || s.Git != RootScopedGit)) {
		return false
	}
	if s.Snapshot.Participant == nil || s.Snapshot.Approval == nil || !bindingID(s.RuntimeID) || !bindingID(s.WorkspaceID) || !absolutePolicyPath(s.Home) || !absolutePolicyPath(s.Scratch) ||
		!digestValue(s.MechanismSHA256) || s.ScratchIdentity.Device == "" || s.ScratchIdentity.Inode == "" || len(s.Executables) == 0 || len(s.Executables) > 16 || len(s.ProtectedImages) > 16 ||
		(s.FilePolicy != authority.RootScopedFiles && (len(s.ProtectedImages) != 0 || s.ProtectedBundle != nil || s.ProtectedState != nil)) ||
		!validProtectedBundle(s.ProtectedBundle) || !validProtectedBundle(s.ProtectedState) ||
		(s.ProtectedState != nil && comparableOverlap(s.ProtectedState.Path, s.Scratch)) ||
		(s.ProtectedBundle != nil && comparableOverlap(s.ProtectedBundle.Path, s.Scratch)) ||
		filepath.Dir(s.Scratch) != "/private/tmp" || !strings.HasPrefix(filepath.Base(s.Scratch), "farol-") || !s.FilePolicy.Valid() || !seatbeltNetworkAllowed(s) ||
		(s.FilePolicy == authority.LegacyProtectedFiles && (s.Git != DenyGit && s.Git != WorkspaceGit && s.Git != QualifiedGitRead)) ||
		(s.FilePolicy == authority.RootScopedFiles && s.Git != RootScopedGit) ||
		(s.Git == QualifiedGitRead && (s.GitRead == nil || !validGitReadSelection(*s.GitRead))) ||
		(s.Git != QualifiedGitRead && s.GitRead != nil) ||
		s.FilePolicy != s.Snapshot.Participant.Grant.FilePolicy || s.FilePolicy != s.Snapshot.Approval.FilePolicy ||
		(s.FilePolicy == authority.LegacyProtectedFiles && protectedPath(s.Scratch, s.Home)) {
		return false
	}
	seen := map[string]bool{}
	for _, pin := range slices.Concat(s.Executables, s.ProtectedImages) {
		if !absolutePolicyPath(pin.Path) || !digestValue(pin.SHA256) || seen[pin.Path] || strings.Contains(pin.Path, ":") || pin.Path == seatbeltExecutable || (s.FilePolicy == authority.LegacyProtectedFiles && protectedPath(pin.Path, s.Home)) {
			return false
		}
		seen[pin.Path] = true
	}
	return true
}

type seatbeltPlan struct {
	source         string
	arguments      []string
	digest         string
	roots          []rootScopeBinding
	gitDirectories []gitReadDirectory
}

func compileSeatbelt(s SeatbeltSelection, command Command) (*seatbeltPlan, error) {
	refuse := func() (*seatbeltPlan, error) {
		return nil, &processsvc.NativeFailure{Reason: processsvc.RefusalConfinementPolicy}
	}
	if !validSelection(s) || !validCommand(command) || command.WorkspaceID != s.WorkspaceID || (command.Binding != nil && (command.Binding.RuntimeID != s.RuntimeID || command.Binding.AdmissionID != s.Snapshot.Participant.Grant.AuthorityID)) {
		return refuse()
	}
	p, a := s.Snapshot.Participant, s.Snapshot.Approval
	workspace, found := authority.FindApproved(*a, s.WorkspaceID)
	scope, scoped := authority.FindScope(p.Grant, s.WorkspaceID)
	if !found || !scoped || !absolutePolicyPath(workspace.Root) || !workspace.ShellVerified || (scope.Access != authority.ReadAccess && scope.Access != authority.WriteAccess) || (workspace.Access != authority.ReadAccess && workspace.Access != authority.WriteAccess) || scope.Mode != authority.Subtree || len(scope.Paths) != 0 || !absolutePolicyPath(scope.Root) ||
		workspace.Root != command.Root || !insidePolicy(workspace.Root, scope.Root) || !insidePolicy(scope.Root, command.Cwd) ||
		(s.FilePolicy == authority.LegacyProtectedFiles && protectedScope(scope.Root, s.Home)) || comparableOverlap(scope.Root, s.Scratch) ||
		p.Grant.ComputerID != a.ComputerID || p.Grant.ComputerGeneration != a.Generation || p.Grant.OwnerID != a.OwnerID ||
		p.Grant.Commands != authority.WorkspaceCommands || a.Commands != authority.WorkspaceCommands || !slices.Contains(p.Grant.Capabilities, authority.Shell) || !slices.Contains(a.Capabilities, authority.Shell) ||
		(command.Write && (scope.Access != authority.WriteAccess || workspace.Access != authority.WriteAccess || p.MutationOwnership != authority.TaskOwnership)) {
		return refuse()
	}
	if s.ProtectedState != nil {
		for _, alias := range mountDenialAliases(s.ProtectedState.Path) {
			if authority.ComparableWithin(alias, command.Cwd) || authority.ComparableWithin(alias, s.Scratch) {
				return refuse()
			}
			for _, pin := range slices.Concat(s.Executables, s.ProtectedImages) {
				if authority.ComparableWithin(alias, pin.Path) {
					return refuse()
				}
			}
		}
	}
	matched := false
	for _, pin := range s.ProtectedImages {
		if comparableOverlap(pin.Path, s.Scratch) {
			return refuse()
		}
	}
	for _, pin := range s.Executables {
		if pin.Path == command.Executable && pin.SHA256 == command.ExecutableSHA256 {
			matched = true
		}
		if comparableOverlap(pin.Path, s.Scratch) {
			return refuse()
		}
	}
	if !matched || (s.FilePolicy == authority.LegacyProtectedFiles && protectedPath(command.Cwd, s.Home)) {
		return refuse()
	}
	if s.Git == WorkspaceGit {
		if !workspace.GitHistoryApproved {
			return refuse()
		}
		if workspace.GitMetadata == nil || (workspace.GitMetadata.GitDirectory != filepath.Join(scope.Root, ".git") || workspace.GitMetadata.CommonDirectory != filepath.Join(scope.Root, ".git")) {
			return refuse() // No inferred linked-worktree/common-dir/config grant.
		}
	}

	// The approval joins by path; the primary root's identity is the
	// command's live witness (path-bound approval).
	selectedScopes := []rootScopeBinding{{scope.WorkspaceID, workspace.Root, scope.Root, command.RootIdentity, scope.Access}}
	var sealedRoots []rootScopeBinding
	if s.FilePolicy == authority.RootScopedFiles || s.Git == QualifiedGitRead {
		var err error
		selectedScopes, err = rootScopedScopes(s, command)
		if err != nil {
			return refuse()
		}
		sealedRoots = selectedScopes
	}
	var gitDirectories []gitReadDirectory
	if s.Git == QualifiedGitRead {
		var err error
		gitDirectories, err = gitReadBindings(s, command, selectedScopes)
		if err != nil {
			return refuse()
		}
	}
	var parameters, reads, writes, execs, denies, parents, executableWrites, rootAnchors, mountDenies, volumeRoots []string
	parameterKeys := map[string]string{}
	add := func(kind, path string, rules *[]string) {
		// Fixed platform paths are quoted policy data, never caller fragments.
		// This avoids turning the finite Python closure into hundreds of argv
		// parameters; command input limits remain unchanged.
		if s.GitRuntimeResources != nil && s.GitRuntimeResources.Python != nil && insidePolicy(pythonRuntimeRoot, path) {
			*rules = append(*rules, fmt.Sprintf("(%s %s)", kind, strconv.Quote(path)))
			return
		}
		key, exists := parameterKeys[path]
		if (s.GitRuntimeResources == nil && s.HostRuntime == nil) || !exists {
			key = fmt.Sprintf("FAROL_%d", len(parameters)/2)
			parameterKeys[path] = key
			parameters = append(parameters, "-D", key+"="+path)
		}
		// Share identical parameters in the installed and Git profiles.
		*rules = append(*rules, fmt.Sprintf("(%s (param %q))", kind, key))
	}
	for _, selected := range selectedScopes {
		add("subpath", selected.ScopeRoot, &reads)
		if command.Write && selected.Access == authority.WriteAccess {
			add("subpath", selected.ScopeRoot, &writes)
		}
		if s.FilePolicy == authority.RootScopedFiles || s.Git == QualifiedGitRead {
			// Runtime dependencies outside these approved roots need a grant too.
			add("subpath", selected.ScopeRoot, &execs)
			add("literal", selected.ScopeRoot, &rootAnchors)
		}
	}
	if err := validateMountDenials(s, command, selectedScopes); err != nil {
		return nil, err
	}
	for _, path := range s.MountDenials {
		for _, alias := range mountDenialAliases(path) {
			add("subpath", alias, &mountDenies)
		}
	}
	if s.RootVolumeOnly {
		for _, root := range append(slices.Clone(selectedScopes), rootScopeBinding{ScopeRoot: s.Scratch}) {
			for _, alias := range mountDenialAliases(root.ScopeRoot) {
				add("subpath", alias, &volumeRoots)
			}
		}
	}
	add("subpath", s.Scratch, &reads)
	add("subpath", s.Scratch, &writes)
	var resourceVolume, pythonRules, hostVolume []string
	if r := s.GitRuntimeResources; r != nil {
		for _, file := range r.resourceFiles() {
			if insidePolicy(pythonRuntimeRoot, file.Path) {
				add("literal", file.Path, &pythonRules)
				continue
			}
			add("literal", file.Path, &reads)
			add("literal", file.Path, &executableWrites)
			add("literal", file.Path, &resourceVolume)
		}
		for _, dir := range r.resourceDirectories() {
			if insidePolicy(pythonRuntimeRoot, dir.Path) {
				add("literal", dir.Path, &pythonRules)
				continue
			}
			add("literal", dir.Path, &reads)
			add("literal", dir.Path, &executableWrites)
			add("literal", dir.Path, &resourceVolume)
		}
		if r.Python != nil {
			add("literal", pythonRuntimeAlias, &parents)
			add("literal", pythonRuntimeAlias, &executableWrites)
			add("literal", pythonRuntimeAlias, &resourceVolume)
		}
		seenParents := map[string]bool{}
		for _, file := range r.resourceFiles() {
			for ancestor := filepath.Dir(file.Path); ancestor != "/"; ancestor = filepath.Dir(ancestor) {
				if !seenParents[ancestor] {
					seenParents[ancestor] = true
					add("literal", ancestor, &parents)
				}
			}
		}
	}
	if r := s.HostRuntime; r != nil {
		// Tool trees supply no write authority. In particular /System/Volumes
		// contains an alternate spelling of user data, not system tools.
		for _, path := range developerTrees {
			rule := fmt.Sprintf("(subpath %q)", path)
			if path == "/System" {
				rule = `(require-all (subpath "/System") (require-not (subpath "/System/Volumes")))`
			}
			reads = append(reads, rule)
			execs = append(execs, rule)
			executableWrites = append(executableWrites, rule)
		}
		// Python and Node resolve their executable through the PATH ancestors.
		seenParents := map[string]bool{}
		for _, dir := range s.toolPath() {
			for parent := filepath.Dir(dir); !seenParents[parent]; parent = filepath.Dir(parent) {
				seenParents[parent] = true
				add("literal", parent, &parents)
			}
			if slices.ContainsFunc(developerTrees, func(root string) bool { return insidePolicy(root, dir) }) ||
				slices.ContainsFunc(selectedScopes, func(scope rootScopeBinding) bool { return insidePolicy(scope.ScopeRoot, dir) }) {
				continue
			}
			add("subpath", dir, &reads)
			add("subpath", dir, &execs)
		}
		// Go writes its transient test executable under TMPDIR.
		add("subpath", s.Scratch, &execs)
		// An exclusion outside the selected scopes can intersect a tool tree.
		for _, exclusion := range slices.Concat(a.ExcludedPaths, p.Grant.ExcludedPaths) {
			for _, alias := range mountDenialAliases(exclusion.Path) {
				add("subpath", alias, &mountDenies)
			}
		}
		underTree := func(p string) bool {
			return slices.ContainsFunc(r.frozen.ReadTrees, func(root string) bool { return insidePolicy(root, p) })
		}
		literal := func(kind, p string) string { return fmt.Sprintf("(%s %s)", kind, strconv.Quote(p)) }
		for _, root := range r.frozen.ReadTrees {
			rule := literal("subpath", root)
			reads = append(reads, rule)
			executableWrites = append(executableWrites, rule)
			hostVolume = append(hostVolume, rule)
			for _, child := range []string{"site-packages", ".git"} {
				denies = append(denies, literal("subpath", filepath.Join(root, child)))
			}
		}
		for _, root := range r.frozen.DeniedTrees {
			denies = append(denies, literal("subpath", root))
		}
		for _, file := range r.frozen.ReadFiles {
			if !underTree(file) {
				rule := literal("literal", file)
				reads = append(reads, rule)
				executableWrites = append(executableWrites, rule)
				hostVolume = append(hostVolume, rule)
			}
		}
		for _, file := range r.frozen.ExecFiles {
			execs = append(execs, literal("literal", file))
		}
		for _, node := range r.frozen.Nodes {
			if node.Kind != "file" && !underTree(node.Path) {
				rule := literal("literal", node.Path)
				parents = append(parents, rule)
				executableWrites = append(executableWrites, rule)
			}
		}
	}
	for _, pin := range s.Executables {
		add("literal", pin.Path, &execs)
		add("literal", pin.Path, &reads)
		add("literal", pin.Path, &executableWrites) // Executable bytes cannot be written.
	}
	for _, pin := range s.ProtectedImages {
		add("literal", pin.Path, &executableWrites)
	}
	if s.ProtectedBundle != nil {
		// Deny all writes to the named directory and every resource below it.
		add("literal", s.ProtectedBundle.Path, &executableWrites)
		add("subpath", s.ProtectedBundle.Path, &executableWrites)
	}
	if s.ProtectedState != nil {
		for _, alias := range mountDenialAliases(s.ProtectedState.Path) {
			add("subpath", alias, &mountDenies)
			add("literal", alias, &rootAnchors)
			for ancestor := filepath.Dir(alias); ancestor != "/"; ancestor = filepath.Dir(ancestor) {
				add("literal", ancestor, &rootAnchors)
			}
		}
	}
	if s.FilePolicy == authority.RootScopedFiles {
		// Protect image ancestors regardless of textual root membership: APFS
		// firmlinks can give the approved root another spelling. These literal
		// unlink denials grant no access and preserve ordinary sibling writes.
		seen := map[string]bool{}
		protected := slices.Concat(s.Executables, s.ProtectedImages)
		if s.GitRuntimeResources != nil {
			protected = append(protected, s.GitRuntimeResources.resourceFiles()...)
		}
		if s.ProtectedBundle != nil {
			protected = append(protected, ExecutablePin{Path: s.ProtectedBundle.Path})
		}
		for _, pin := range protected {
			for ancestor := filepath.Dir(pin.Path); ancestor != "/"; ancestor = filepath.Dir(ancestor) {
				if !seen[ancestor] {
					seen[ancestor] = true
					add("literal", ancestor, &rootAnchors)
				}
			}
		}
	}
	for _, exclusion := range append(append([]authority.Exclusion(nil), a.ExcludedPaths...), p.Grant.ExcludedPaths...) {
		if exclusion.WorkspaceID != s.WorkspaceID {
			continue
		}
		if !absolutePolicyPath(exclusion.Path) || !authority.ComparableWithin(workspace.Root, exclusion.Path) ||
			authority.ComparableWithin(exclusion.Path, command.Cwd) || authority.ComparableWithin(exclusion.Path, s.Scratch) {
			return refuse()
		}
		for _, pin := range s.Executables {
			if authority.ComparableWithin(exclusion.Path, pin.Path) {
				return refuse()
			}
		}
		add("subpath", exclusion.Path, &denies)
	}
	var secrets []string
	if s.FilePolicy == authority.LegacyProtectedFiles {
		// Deny credential stores regardless of a selected workspace enclosing HOME.
		for _, store := range credentialStores {
			add("subpath", filepath.Join(s.Home, store), &secrets)
			for _, selected := range selectedScopes {
				add("subpath", filepath.Join(selected.ScopeRoot, store), &secrets)
			}
		}
		for _, store := range homeOnlyCredentialStores {
			add("subpath", filepath.Join(s.Home, store), &secrets)
		}
	}
	if s.Git == DenyGit {
		add("subpath", filepath.Join(scope.Root, ".git"), &secrets)
	}
	for _, selected := range selectedScopes {
		for ancestor := filepath.Dir(selected.ScopeRoot); ancestor != "/"; ancestor = filepath.Dir(ancestor) {
			add("literal", ancestor, &parents)
		}
	}
	if !slices.Equal(command.Environment, seatbeltEnvironment(s, command.Write)) {
		return refuse()
	}
	if s.UserGitSettings {
		for _, name := range []string{".gitconfig", ".config/git/config", ".config/git/ignore", ".config/git/attributes"} {
			add("literal", filepath.Join(s.Home, name), &reads)
		}
		for _, name := range []string{s.Home, filepath.Join(s.Home, ".config"), filepath.Join(s.Home, ".config", "git")} {
			add("literal", name, &parents)
		}
	}
	pythonDeclaration := ""
	if len(pythonRules) > 0 {
		pythonDeclaration = "\n(define farol-python-data (require-any " + strings.Join(pythonRules, " ") + "))"
		reads = append(reads, "farol-python-data")
		executableWrites = append(executableWrites, "farol-python-data")
		resourceVolume = append(resourceVolume, "farol-python-data")
	}
	source := `(version 1)
(import "dyld-support.sb")
(deny default)` + pythonDeclaration + `
(allow process-fork)
(allow signal (target self))
(allow file-read* (subpath "/System/Library") (subpath "/usr/lib") (literal "/dev/null") (literal "/dev/urandom") ` + strings.Join(reads, " ") + `)
(allow process-exec ` + strings.Join(execs, " ") + `)
(allow file-write* (literal "/dev/null") (literal "/dev/stdout") (literal "/dev/stderr") (regex #"^/dev/fd/[0-9]+$") ` + strings.Join(writes, " ") + `)
(deny file-write* ` + strings.Join(executableWrites, " ") + `)`
	if s.HostRuntime != nil {
		// Node resolves userInfo through libinfo. xargs sizes argv and sort
		// sizes its buffers. make needs the Xcode selector, license, SDK
		// parent and two frameworks. curl initializes LibreSSL for --version.
		source += `
(allow mach-lookup (global-name "com.apple.system.opendirectoryd.libinfo"))
(allow file-read-metadata (literal "/Applications"))
(allow sysctl-read (sysctl-name "kern.argmax") (sysctl-name "hw.pagesize") (sysctl-name "hw.memsize"))
(allow file-read* (literal "/private/var/select/developer_dir") (literal "/Library/Preferences/com.apple.dt.Xcode.plist") (literal "/private/etc/ssl/openssl.cnf")
 (subpath "/Library/Apple/System/Library/PrivateFrameworks/MobileDevice.framework")
 (subpath "/Library/Apple/System/Library/PrivateFrameworks/Mercury.framework"))`
	}
	if len(resourceVolume) > 0 {
		// Data-only grants never become executable, including inside a broad root.
		// Evaluate the filesystem boundary on every access, not only at launch.
		source += "\n(deny process-exec " + strings.Join(resourceVolume, " ") + ")"
		source += "\n(deny file-read* file-write* process-exec (require-all (require-any " + strings.Join(resourceVolume, " ") + ") (require-not (require-all (mount-root-literal \"/\") (filesystem-name \"apfs\")))))"
	}
	if len(hostVolume) > 0 {
		source += "\n(deny file-read* file-write* process-exec (require-all (require-any " + strings.Join(hostVolume, " ") + ") (require-not (require-all (mount-root-literal \"/\") (filesystem-name \"apfs\")))))"
	}
	if s.RootVolumeOnly {
		// The kernel evaluates the mount root on every access, including volumes
		// attached after execution starts. Data firmlinks have logical mount root /.
		// This is deliberately narrower than admitting arbitrary local APFS volumes.
		source += "\n(deny file-read* file-write* process-exec (require-all (require-any " + strings.Join(volumeRoots, " ") + ") (require-not (require-all (mount-root-literal \"/\") (filesystem-name \"apfs\")))))"
	}
	if len(mountDenies) > 0 {
		source += "\n(deny file-read* file-write* process-exec " + strings.Join(mountDenies, " ") + ")"
	}
	if len(secrets) > 0 {
		source += "\n(deny file-read* file-write* " + strings.Join(secrets, " ") + ")"
	}
	if s.FilePolicy == authority.LegacyProtectedFiles {
		source += `
(deny file-read* file-write* (regex #"` + credentialRegex() + `"))`
	} else {
		source += "\n; approved-roots-v1: path grants, not object-level exclusions"
		// Go reads numeric HW_PAGESIZE, named hw.pagesize_compat by Darwin,
		// before it can allocate a heap (not the distinct hw.pagesize node).
		// CPU count sizes the scheduler. These read-only machine constants do
		// not grant arbitrary sysctl reads/writes or relax file/network policy.
		source += `
(allow sysctl-read (sysctl-name "hw.pagesize_compat") (sysctl-name "hw.ncpu"))`
		// Ordinary Git checks its optional system configuration even when absent.
		// Metadata makes absence observable; configuration contents and includes
		// still need an explicit approved root, with no environment override.
		if s.Git == RootScopedGit {
			// Git's untracked cache calls Darwin uname, which reads these five
			// exact nodes. Keep ordinary Git configuration; grant neither other
			// sysctl reads nor any sysctl writes.
			source += `
(allow sysctl-read (sysctl-name "kern.ostype") (sysctl-name "kern.hostname") (sysctl-name "kern.osrelease") (sysctl-name "kern.version") (sysctl-name "hw.machine"))`
			source += "\n(allow file-read-metadata file-test-existence (literal \"/etc\") (literal \"/private/etc\") (literal \"/etc/gitconfig\") (literal \"/private/etc/gitconfig\"))"
			// /bin/sh inspects its system selector before re-executing a shell.
			for _, image := range s.Executables {
				if image.Path == "/bin/sh" {
					source += "\n(allow file-read-metadata file-test-existence (literal \"/private\") (literal \"/private/var\") (literal \"/private/var/select\") (literal \"/private/var/select/sh\"))"
					break
				}
			}
		}
		for _, anchor := range rootAnchors {
			// Preserve the named root across operations; this is not a filename ban.
			source += "\n(deny file-write-unlink (require-all " + anchor + " (vnode-type DIRECTORY)))"
		}
	}
	if s.Network == authority.NoNetwork {
		source += "\n(deny network*)"
	} else {
		source += "\n(allow network*)"
	}
	if len(denies) > 0 {
		source += "\n(deny file-read* file-write* " + strings.Join(denies, " ") + ")"
	}
	if len(parents) > 0 {
		source += "\n(allow file-read-metadata " + strings.Join(parents, " ") + ")"
	}
	if s.Git == DenyGit {
		source += `
(deny file-read* file-write* (regex #"/[.]git(/|$)"))`
	}
	for _, anchor := range rootAnchors {
		if s.Git == QualifiedGitRead {
			source += "\n(deny file-write-unlink (require-all " + anchor + " (vnode-type DIRECTORY)))"
		}
	}
	// Keep policy input out of the profile language: paths are only -D values.
	arguments := append(parameters, "-p", source, "--")
	encoded, err := json.Marshal(struct {
		Source              string
		Arguments           []string
		ScratchIdentity     authority.RootIdentity
		Pins                []ExecutablePin
		ProtectedImages     []ExecutablePin      `json:",omitempty"`
		Roots               []rootScopeBinding   `json:",omitempty"`
		GitRead             *GitReadSelection    `json:",omitempty"`
		GitDirectories      []gitReadDirectory   `json:",omitempty"`
		ProtectedBundle     *ProtectedBundle     `json:",omitempty"`
		ProtectedState      *ProtectedBundle     `json:",omitempty"`
		GitRuntimeResources *GitRuntimeResources `json:",omitempty"`
		UserGitSettings     bool                 `json:",omitempty"`
		HostRuntime         *HostRuntimePlan     `json:",omitempty"`
	}{source, arguments, s.ScratchIdentity, s.Executables, s.ProtectedImages, sealedRoots, s.GitRead, gitDirectories, s.ProtectedBundle, s.ProtectedState, s.GitRuntimeResources, s.UserGitSettings, s.HostRuntime})
	if err != nil {
		return refuse()
	}
	digest := sha256.Sum256(encoded)
	return &seatbeltPlan{source: source, arguments: arguments, digest: hex.EncodeToString(digest[:]), roots: sealedRoots, gitDirectories: gitDirectories}, nil
}

// Environment is constructed from trusted policy, then matched exactly. Neither
// mode copies ambient tokens or loader overrides. Legacy keeps isolated HOME and
// disabled external Git config; root-scoped mode uses explicit HOME and ordinary
// Git configuration subject to the SAME sandbox roots. Neither permits prompts.
func (s *Seatbelt) Environment(write bool) []string { return seatbeltEnvironment(s.selection, write) }
func seatbeltEnvironment(s SeatbeltSelection, write bool) []string {
	var variables []string
	if s.HostRuntime != nil {
		variables = s.developerEnvironment(write)
	} else {
		var dirs []string
		for _, pin := range s.Executables {
			if dir := filepath.Dir(pin.Path); !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
		slices.Sort(dirs)
		variables = []string{"PATH=" + strings.Join(dirs, ":"), "LANG=C", "LC_ALL=C"}
	}
	locks := "0"
	if write {
		locks = "1"
	}
	if s.FilePolicy == authority.RootScopedFiles || s.Git == QualifiedGitRead {
		// Explicit host values, not os.Environ: no inherited tokens/loader options.
		// User Git config needs explicit owner approval below; project config and
		// hooks keep their normal scoped behavior. HOME alone grants no access.
		environment := []string{"HOME=" + s.Home, "TMPDIR=" + s.Scratch, "XDG_CONFIG_HOME=" + filepath.Join(s.Home, ".config"),
			variables[0], "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=" + locks}
		environment = append(environment, variables[1:]...)
		if s.HostRuntime != nil {
			environment = append(environment, "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1")
			if s.HostRuntime.frozen.GitExecPath != "" {
				environment = append(environment, "GIT_EXEC_PATH="+s.HostRuntime.frozen.GitExecPath, "GIT_TEMPLATE_DIR="+s.HostRuntime.frozen.GitTemplateDirectory)
			}
		}
		if s.Git == RootScopedGit && !s.UserGitSettings {
			environment[2] = "XDG_CONFIG_HOME=" + s.Scratch
			environment = append(environment, "GIT_CONFIG_GLOBAL=/dev/null")
		}
		if s.Git == QualifiedGitRead && s.GitRead != nil {
			// Explicit metadata selection prevents a changed commondir file from
			// redirecting this read. This value still supplies no scope authority.
			environment = append(environment, "GIT_COMMON_DIR="+s.GitRead.CommonDirectory)
		}
		return environment
	}
	return []string{"HOME=" + s.Scratch, "TMPDIR=" + s.Scratch, "XDG_CONFIG_HOME=" + filepath.Join(s.Scratch, ".config"), variables[0],
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=" + locks, "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}
}

var _ Qualification = (*Seatbelt)(nil)

func credentialRegex() string {
	var patterns []string
	for _, store := range credentialStores {
		var pattern strings.Builder
		for _, r := range store {
			switch {
			case r == '.':
				pattern.WriteString("[.]")
			case r >= 'a' && r <= 'z':
				fmt.Fprintf(&pattern, "[%c%c]", r, r-'a'+'A')
			case r >= 'A' && r <= 'Z':
				fmt.Fprintf(&pattern, "[%c%c]", r-'A'+'a', r)
			default:
				pattern.WriteRune(r)
			}
		}
		if store == ".env" {
			pattern.WriteString("([.][^/]*)?")
		}
		patterns = append(patterns, pattern.String())
	}
	return "/(" + strings.Join(patterns, "|") + ")(/|$)"
}

// This comparison is only policy correlation. Current permission/lifetime remain
// in the existing lease/domain authorizer, including every revocation/generation
// check. Expiration timestamps are not profile rules and are never extended here.
func (s *Seatbelt) matchesPolicy(command Command, snapshot port.AccessSnapshot) bool {
	if s == nil || snapshot.Participant == nil || snapshot.Approval == nil {
		return false
	}
	original := s.selection.Snapshot.Participant
	current := snapshot.Participant
	if current.ParticipantID != original.ParticipantID || current.Grant.Identity != original.Grant.Identity || current.Grant.AuthorityID != original.Grant.AuthorityID || current.Grant.ComputerID != original.Grant.ComputerID || current.Grant.ComputerGeneration != original.Grant.ComputerGeneration || snapshot.Approval.Generation != s.selection.Snapshot.Approval.Generation || snapshot.Approval.ComputerID != s.selection.Snapshot.Approval.ComputerID {
		return false
	}
	before, err := compileSeatbelt(s.selection, command)
	if err != nil {
		return false
	}
	selection := s.selection
	selection.Snapshot = snapshot
	after, err := compileSeatbelt(selection, command)
	return err == nil && before.digest == after.digest
}

func (p *Preparer) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	selected, ok := p.qualification.(*Seatbelt)
	return ok && selected.matchesPolicy(p.template, snapshot)
}
func (p *Prepared) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	native, ok := p.boundary.(nativeBoundary)
	if !ok {
		return false
	}
	selected, ok := native.qualification.(*Seatbelt)
	return ok && selected.matchesPolicy(p.command, snapshot)
}

var _ processsvc.PolicyBound = (*Preparer)(nil)
var _ processsvc.PolicyBound = (*Prepared)(nil)

// Read and execute roots for installed programs and their dependencies.
var developerTrees = []string{
	"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/libexec", "/usr/lib", "/usr/share",
	"/System", "/Library/Developer", "/Library/Frameworks", "/Applications/Xcode.app", "/opt/homebrew", "/usr/local",
}

// Login contains only the owner's shell identity, search path and cache paths.
// It is supplied by the host, never by the command request.
type Login struct {
	User, Shell, Lang, Path       string
	GoCache, GoModCache, NPMCache string
}

func (s SeatbeltSelection) toolPath() []string {
	var dirs []string
	for _, dir := range filepath.SplitList(s.Login.Path) {
		// A PATH entry must not expose the home directory or its parents.
		if !absolutePolicyPath(dir) || authority.ComparableWithin(dir, s.Home) ||
			comparableOverlap(dir, s.Scratch) || protectedPath(dir, s.Home) ||
			authority.ComparableWithin("/System/Volumes", dir) || slices.Contains(dirs, dir) {
			continue
		}
		dirs = append(dirs, dir)
	}
	// A desktop launch can inherit only /usr/bin and /bin. Keep the
	// owner's order and supply missing standard locations last.
	for _, dir := range []string{filepath.Join(s.Home, ".local/bin"), filepath.Join(s.Home, "go/bin"), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func (s SeatbeltSelection) cacheEnvironment(write bool) []string {
	// A failed scope check yields no writable roots. Compilation refuses
	// the command independently before comparing the environment.
	roots, _ := rootScopedScopes(s, Command{Write: write})
	var env []string
	for _, cache := range []struct{ name, configured, relative, temporary string }{
		{"GOCACHE", s.Login.GoCache, "Library/Caches/go-build", "go-build"},
		{"GOMODCACHE", s.Login.GoModCache, "go/pkg/mod", "go-mod"},
		{"npm_config_cache", s.Login.NPMCache, ".npm", "npm"},
	} {
		path := cache.configured
		if path == "" {
			path = filepath.Join(s.Home, cache.relative)
		}
		if !absolutePolicyPath(path) || !slices.ContainsFunc(roots, func(r rootScopeBinding) bool {
			return r.Access == authority.WriteAccess && insidePolicy(r.ScopeRoot, path)
		}) || slices.ContainsFunc(developerTrees, func(dir string) bool { return insidePolicy(dir, path) }) ||
			s.ProtectedState != nil && insidePolicy(s.ProtectedState.Path, path) ||
			s.ProtectedBundle != nil && insidePolicy(s.ProtectedBundle.Path, path) {
			path = filepath.Join(s.Scratch, cache.temporary)
		} else if cache.configured == "" {
			continue
		}
		env = append(env, cache.name+"="+path)
	}
	return env
}

func (s SeatbeltSelection) developerEnvironment(write bool) []string {
	lang := s.Login.Lang
	if lang == "" {
		lang = "en_US.UTF-8"
	}
	env := []string{"PATH=" + strings.Join(s.toolPath(), ":"), "LANG=" + lang,
		"USER=" + s.Login.User, "SHELL=" + s.Login.Shell}
	return append(env, s.cacheEnvironment(write)...)
}
