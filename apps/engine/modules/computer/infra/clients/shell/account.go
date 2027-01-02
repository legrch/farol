package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
)

// ForGrant selects once, from the connector participant's effective commands.
// A refusal from either producer never consults the other one.
func ForGrant(commands authority.Commands, restricted func() capabilityport.ShellSelector, lifetime context.Context, now clock.Clock) capabilityport.ShellSelector {
	if commands != authority.FullCommands {
		return restricted()
	}
	return fullSelection(lifetime, now, loginAccount)
}

type account struct {
	name  string
	home  string
	shell string
}

func loginAccount(ctx context.Context) (account, error) {
	uid := strconv.Itoa(os.Getuid())
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/dscacheutil", "-q", "user", "-a", "uid", uid)
	case "linux":
		cmd = exec.CommandContext(ctx, "/usr/bin/getent", "passwd", uid)
	default:
		return account{}, ErrUnavailable
	}
	cmd.Env = []string{"LC_ALL=C"}
	raw, err := cmd.Output()
	if err != nil {
		return account{}, ErrUnavailable
	}
	return parseAccount(runtime.GOOS, uid, string(raw))
}

func parseAccount(system, uid, raw string) (account, error) {
	var a account
	raw = strings.Trim(raw, "\n")
	switch system {
	case "linux":
		fields := strings.Split(raw, ":")
		if len(fields) != 7 || fields[2] != uid || strings.Contains(raw, "\n") {
			return account{}, ErrUnavailable
		}
		a = account{fields[0], fields[5], fields[6]}
	case "darwin":
		fields := map[string]string{}
		for _, line := range strings.Split(raw, "\n") {
			name, value, ok := strings.Cut(line, ": ")
			if !ok || fields[name] != "" {
				return account{}, ErrUnavailable
			}
			fields[name] = value
		}
		if fields["uid"] != uid {
			return account{}, ErrUnavailable
		}
		a = account{fields["name"], fields["dir"], fields["shell"]}
	}
	if a.name == "" || !filepath.IsAbs(a.home) || !filepath.IsAbs(a.shell) || strings.ContainsRune(raw, 0) {
		return account{}, ErrUnavailable
	}
	return a, nil
}

func (a account) environment(inherited []string) []string {
	env := []string{"HOME=" + a.home, "SHELL=" + a.shell, "USER=" + a.name, "LOGNAME=" + a.name}
	for _, entry := range inherited {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || strings.HasPrefix(name, "FAROL_") || strings.HasPrefix(name, "ELECTRON_") || strings.HasPrefix(name, "NODE_CHANNEL_") {
			continue
		}
		switch name {
		case "HOME", "SHELL", "USER", "LOGNAME", "PWD", "OLDPWD", "NODE_UNIQUE_ID":
			continue
		}
		env = append(env, entry)
	}
	return env
}

// Inspect only one level of stable nvm releases. Ignore an oversized listing
// instead of selecting a version from a filesystem-dependent partial result.
func newestNodeBin(home string) string {
	root := filepath.Join(home, ".nvm/versions/node")
	dir, err := os.Open(root)
	if err != nil {
		return ""
	}
	defer dir.Close()
	entries, err := dir.ReadDir(1025)
	if err != nil || len(entries) > 1024 {
		return ""
	}
	var best []uint64
	var bin string
	for _, entry := range entries {
		var major, minor, patch uint64
		if !entry.IsDir() {
			continue
		}
		if _, err := fmt.Sscanf(entry.Name(), "v%d.%d.%d", &major, &minor, &patch); err != nil ||
			entry.Name() != fmt.Sprintf("v%d.%d.%d", major, minor, patch) {
			continue
		}
		version := []uint64{major, minor, patch}
		if slices.Compare(version, best) > 0 {
			best, bin = version, filepath.Join(root, entry.Name(), "bin")
		}
	}
	return bin
}

// Resolve the login once. Finder can supply just the system directories.
// Neither login files nor version managers run during discovery.
func (a account) workspaceLogin(root, gitBin string) processclient.Login {
	system := []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	var candidates []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) && !slices.Contains(system, filepath.Clean(dir)) {
			candidates = append(candidates, dir)
		}
	}
	home := func(path string) string { return filepath.Join(a.home, path) }
	candidates = append(candidates, home(".local/bin"), home("go/bin"), home(".cargo/bin"),
		filepath.Join(root, "opt/homebrew/bin"), filepath.Join(root, "opt/homebrew/sbin"), filepath.Join(root, "usr/local/bin"), gitBin)
	for _, dir := range system {
		candidates = append(candidates, filepath.Join(root, dir))
	}
	candidates = append(candidates, filepath.Join(root, "usr/local/go/bin"), home(".volta/bin"), home(".bun/bin"),
		newestNodeBin(a.home), home(".asdf/shims"))
	var dirs []string
	seen := map[string]bool{}
	for _, dir := range candidates {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		physical, err := filepath.EvalSymlinks(dir)
		if err != nil || strings.Contains(physical, ":") || slices.Contains(dirs, physical) {
			continue
		}
		if info, err := os.Stat(physical); err == nil && info.IsDir() {
			dirs = append(dirs, physical)
		}
	}
	return processclient.Login{
		User:       a.name,
		Shell:      a.shell,
		Lang:       os.Getenv("LANG"),
		Path:       strings.Join(dirs, ":"),
		GoCache:    os.Getenv("GOCACHE"),
		GoModCache: os.Getenv("GOMODCACHE"),
		NPMCache:   os.Getenv("npm_config_cache"),
	}
}

type fullShell struct {
	lifetime context.Context
	now      clock.Clock
	lookup   func(context.Context) (account, error)
}

func fullSelection(lifetime context.Context, now clock.Clock, lookup func(context.Context) (account, error)) capabilityport.ShellSelector {
	return fullShell{
		lifetime: lifetime,
		now:      now,
		lookup:   lookup,
	}
}

func (s fullShell) Select(ctx context.Context, params capabilityport.SelectShellParams) (*capabilityport.SelectShellResult, error) {
	lease, in := params.Execution, params.Input
	lifetime, now := s.lifetime, s.now
	if ctx == nil || lease == nil || lifetime == nil || lifetime.Err() != nil || now == nil || !now.Now().Before(lease.Deadline()) {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithDeadline(ctx, lease.Deadline())
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	var snapshot authority.Snapshot
	var root string
	err := lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: lease.Binding().ParticipantID,
		Inspect: func(current authority.Snapshot) error {
			p, a := current.Participant, current.Approval
			if p == nil || a == nil || snapshot.Participant != nil || p.Grant.Commands != authority.FullCommands || a.Commands != authority.FullCommands || p.Grant.Network != authority.ApprovedNetwork || a.Network != authority.ApprovedNetwork {
				return ErrUnavailable
			}
			if in.WorkspaceID != "" {
				folder, ok := authority.FindApproved(*a, in.WorkspaceID)
				if !ok {
					return authority.Fail("PROCESS_PREPARATION_SCOPE_REFUSED", "computer-policy")
				}
				root = folder.Root
			}
			action := authority.Action{
				Identity: lease.Binding().Identity,
				Operation: authority.Operation{
					Kind:        authority.Shell,
					WorkspaceID: in.WorkspaceID,
					Write:       true,
				},
			}
			if err := authority.AuthorizeComputer(*p, *a, action, now.Now()); err != nil {
				return err
			}
			participant, approval := p.Clone(), a.Clone()
			snapshot = authority.Snapshot{
				Participant: &participant,
				Approval:    &approval,
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	if snapshot.Participant == nil {
		return nil, ErrUnavailable
	}
	owner, err := s.lookup(ctx)
	if err != nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if root == "" {
		root = owner.home
	}
	cwd := in.RelativeCwd
	if !filepath.IsAbs(cwd) {
		// Leave parent components intact until the filesystem follows symlinks.
		cwd = root + "/" + cwd
	}
	prepared, err := processclient.Full(lifetime, now, snapshot, in, cwd, owner.shell, owner.environment(os.Environ()))
	if err != nil {
		return nil, err
	}
	return &capabilityport.SelectShellResult{Prepared: prepared}, nil
}
