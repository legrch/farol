// Package filesystem implements descriptor-bound Computer workspace reads.
// Native authority is rechecked here independently of application admission.
package filesystem

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"golang.org/x/sys/unix"
)

const maxReadBytes = 256 * 1024

// Workspace owns no mutable authority or shared request state.
type Workspace struct {
	homeDirectory string
	filePolicy    authority.FilePolicy
	afterRead     func() // Package-private deterministic fault point; never configured by a caller.
	beforeTarget  func() // Package-private fault point before a read opens its target.
	searches      *searchGate
}

// New requires the trusted host home; it is never selected by a tool request.
func New(homeDirectory string) *Workspace { return &Workspace{homeDirectory: homeDirectory} }

// NewWithFilePolicy is selected by trusted composition after the owner accepts
// the policy meaning. A tool request cannot choose this constructor. RootScoped
// removes built-in filename bans, not descriptor authority, explicit restrictions,
// no-follow/physical-root checks, byte limits, or compare-and-swap protection.
func NewWithFilePolicy(homeDirectory string, selected authority.FilePolicy) (*Workspace, error) {
	if !selected.Valid() {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if _, err := components(homeDirectory, true, false); err != nil {
		return nil, err
	}
	return &Workspace{homeDirectory: homeDirectory, filePolicy: selected}, nil
}

func refusal(code string) error {
	return &authority.Failure{Code: code, Source: "native-workspace", Retry: "never"}
}

// permissionDenied is the category of a path the operating system refused.
const permissionDenied = "os_permission_denied"

// pathRefusal records only fixed categories, never native error text or paths.
func pathRefusal(stage, reason string) error {
	return &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: stage, Reason: reason}
}

// Native request roots and approved ancestors require a named component,
// matching the TS adapter and safe_open.py. Pure authority accepts "/" for
// scope algebra; that alone does not establish native execution capability.
func components(value string, absolute, allowRoot bool) ([]string, error) {
	if allowRoot && value == "." && !absolute {
		return nil, nil
	}
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > 4096 || strings.Contains(value, "\\") || strings.HasSuffix(value, "/") || strings.HasPrefix(value, "/") != absolute {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if absolute {
		value = value[1:]
	}
	parts := strings.Split(value, "/")
	if len(parts) > 256 {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return nil, refusal("WORKSPACE_INVALID_REQUEST")
			}
		}
	}
	return parts, nil
}

func under(prefix, value []string) bool {
	return authority.ComparableWithin("/"+strings.Join(prefix, "/"), "/"+strings.Join(value, "/"))
}

type policy struct {
	denied [][]string
	exact  []string
}

func (w *Workspace) parsePolicy(d storeport.Descriptor) (policy, error) {
	p := policy{exact: d.ExactFilePaths}
	if w == nil || !w.filePolicy.Valid() || !d.FilePolicy.Valid() || d.FilePolicy != w.filePolicy {
		return p, refusal("WORKSPACE_INVALID_REQUEST")
	}
	home, err := components(w.homeDirectory, true, false)
	if err != nil {
		return p, err
	}
	root, err := components(d.Root, true, false)
	if err != nil {
		return p, err
	}
	var prefixes []string
	if w.filePolicy == authority.LegacyProtectedFiles {
		// Agent stores (.codex/.claude) follow ordinary owner/task grants, including
		// explicit exclusions. Their directory names alone never veto an approved root.
		mandatory := []string{".env", ".ssh", ".aws", ".gnupg", ".git", ".git-credentials", ".netrc", ".pypirc", ".docker/config.json", ".kube/config", "Library/Keychains"}
		prefixes = append(prefixes, mandatory...)
		// Repository .npmrc follows owner/task scope; only HOME/.npmrc is mandatory.
		for _, store := range append(append([]string{}, mandatory...), ".npmrc") {
			if store == ".env" || store == ".git" {
				continue
			}
			absolute := append(append([]string{}, home...), strings.Split(store, "/")...)
			if under(absolute, root) {
				return p, refusal("WORKSPACE_PATH_REFUSED")
			}
			if under(root, absolute) {
				prefixes = append(prefixes, strings.Join(absolute[len(root):], "/"))
			}
		}
	}
	prefixes = append(prefixes, d.DeniedPaths...)
	unique := make([]string, 0, len(prefixes))
	seen := map[string]bool{}
	for _, path := range prefixes {
		if !seen[path] {
			unique = append(unique, path)
			seen[path] = true
		}
	}
	if len(unique) > 64 || len(d.ExactFilePaths) > 1000 {
		return p, refusal("WORKSPACE_POLICY_TOO_LARGE")
	}
	for _, path := range unique {
		parts, err := components(path, false, false)
		if err != nil {
			return p, err
		}
		p.denied = append(p.denied, parts)
	}
	for _, path := range d.ExactFilePaths {
		if _, err := components(path, false, false); err != nil {
			return p, err
		}
	}
	return p, nil
}
func (p policy) denies(parts []string) bool {
	for _, prefix := range p.denied {
		if under(prefix, parts) {
			return true
		}
	}
	return false
}
func (p policy) permitsFile(path string) bool {
	if p.exact == nil {
		return true
	}
	for _, allowed := range p.exact {
		if path == allowed {
			return true
		}
	}
	return false
}

func openError(err error) error {
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return refusal("WORKSPACE_NOT_FOUND")
	}
	return refusal("WORKSPACE_PATH_REFUSED")
}
func openAtError(err error, stage string) error {
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		return pathRefusal(stage, permissionDenied)
	}
	return openError(err)
}
func directory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil { // ENOTDIR also names a refused symlink, not an absent path.
		var s unix.Stat_t
		if unix.Fstatat(parent, name, &s, unix.AT_SYMLINK_NOFOLLOW) == nil && s.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, pathRefusal("ancestor", "link_not_supported")
		}
		return -1, openAtError(err, "ancestor")
	}
	return fd, nil
}
func stat(fd int) (unix.Stat_t, error) { var s unix.Stat_t; err := unix.Fstat(fd, &s); return s, err }

func openRoot(d storeport.Descriptor) (int, error) {
	fd, _, err := openedRoot(d)
	return fd, err
}

// openedRoot observes the approved ancestor while opening the no-follow chain.
// The binding is usable only after the caller completes its final root recheck.
func openedRoot(d storeport.Descriptor) (int, *storeport.DirectoryBinding, error) {
	parts, err := components(d.Root, true, false)
	if err != nil {
		return -1, nil, err
	}
	approved, err := components(d.ApprovedRoot.Path, true, false)
	if err != nil {
		return -1, nil, err
	}
	if len(approved) > len(parts) {
		return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	for i, part := range approved {
		if parts[i] != part {
			return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
	}
	for _, raw := range []string{d.ApprovedRoot.Device, d.ApprovedRoot.Inode} {
		if len(raw) == 0 || len(raw) > 20 {
			return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
		for _, r := range raw {
			if r < '0' || r > '9' {
				return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
			}
		}
	}
	// The saved pair is the approval record's diagnostic observation, not an
	// authority input: an approved workspace is the folder at its path (owner
	// decision 2026-11-22). It must stay well formed, but a reboot that
	// renumbers the volume no longer refuses. Physical continuity within one
	// operation is still enforced by the held no-follow descriptors and the
	// caller's live before/after root recheck.
	if _, err := strconv.ParseUint(d.ApprovedRoot.Device, 10, 64); err != nil || len(d.ApprovedRoot.Device) > 20 {
		return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	if _, err := strconv.ParseUint(d.ApprovedRoot.Inode, 10, 64); err != nil || len(d.ApprovedRoot.Inode) > 20 {
		return -1, nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, openAtError(err, "root")
	}
	var ancestor unix.Stat_t
	for i, part := range parts {
		child, err := directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, nil, err
		}
		fd = child
		if i == len(approved)-1 {
			// The approved ancestor must still be a real, statable directory;
			// its live identity is this operation's witness of it.
			a, err := stat(fd)
			if err != nil {
				unix.Close(fd)
				return -1, nil, refusal("WORKSPACE_PATH_REFUSED")
			}
			ancestor = a
		}
	}
	s, err := stat(fd)
	if err != nil {
		unix.Close(fd)
		return -1, nil, refusal("WORKSPACE_PATH_REFUSED")
	}
	// Owner decision D49 (2026-11-25): the root must belong to the current user,
	// but a root that other local users can write to (mode&0022) is allowed and
	// marked, so the UI can warn. Security boundaries live in the sandbox, as in
	// the agent tools this product sits beside; a foreign-owned root stays refused.
	if s.Uid != uint32(os.Getuid()) {
		unix.Close(fd)
		return -1, nil, pathRefusal("root", "unsafe_root")
	}
	return fd, &storeport.DirectoryBinding{
		Root:             "/" + strings.Join(parts, "/"),
		ApprovedRoot:     port.Root{Path: "/" + strings.Join(approved, "/"), Device: d.ApprovedRoot.Device, Inode: d.ApprovedRoot.Inode},
		Physical:         port.Root{Path: "/" + strings.Join(parts, "/"), Device: strconv.FormatUint(uint64(s.Dev), 10), Inode: strconv.FormatUint(s.Ino, 10)},
		ApprovedPhysical: port.Root{Path: "/" + strings.Join(approved, "/"), Device: strconv.FormatUint(uint64(ancestor.Dev), 10), Inode: strconv.FormatUint(ancestor.Ino, 10)},
		WritableByOthers: s.Mode&0022 != 0,
	}, nil
}

func walk(root int, parts []string) (int, error) {
	fd, err := unix.Dup(root)
	if err != nil {
		return -1, refusal("WORKSPACE_PATH_REFUSED")
	}
	unix.CloseOnExec(fd)
	for _, part := range parts {
		child, err := directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = child
	}
	return fd, nil
}

func regular(parent int, name string) (int, unix.Stat_t, error) {
	var listed unix.Stat_t
	if err := unix.Fstatat(parent, name, &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, listed, openAtError(err, "target")
	}
	if listed.Mode&unix.S_IFMT == unix.S_IFLNK {
		return -1, listed, pathRefusal("target", "link_not_supported")
	}
	if listed.Mode&unix.S_IFMT != unix.S_IFREG {
		return -1, listed, refusal("WORKSPACE_NOT_A_FILE")
	}
	if listed.Nlink != 1 {
		return -1, listed, pathRefusal("target", "hardlink_not_supported")
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, listed, openAtError(err, "target")
	}
	opened, err := stat(fd)
	if err != nil || !stable(listed, opened) || opened.Nlink != 1 {
		unix.Close(fd)
		return -1, listed, refusal("WORKSPACE_RACE_DETECTED")
	}
	return fd, opened, nil
}

func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return refusal("WORKSPACE_REQUEST_CANCELLED")
	}
	return nil
}

// recheckBinding reopens the root chain and requires both the effective root
// and the approved ancestor to be the same live directories this operation
// opened, so a narrowed operation cannot pass over a replaced ancestor.
func recheckBinding(d storeport.Descriptor, opened *storeport.DirectoryBinding) error {
	fd, after, err := openedRoot(d)
	if err != nil {
		return err
	}
	unix.Close(fd)
	if opened == nil || after.Physical != opened.Physical || after.ApprovedPhysical != opened.ApprovedPhysical {
		return refusal("WORKSPACE_ROOT_CHANGED")
	}
	return nil
}

func recheckRoot(d storeport.Descriptor, before unix.Stat_t) error {
	fd, err := openRoot(d)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	after, err := stat(fd)
	if err != nil || before.Dev != after.Dev || before.Ino != after.Ino {
		return refusal("WORKSPACE_ROOT_CHANGED")
	}
	return nil
}
