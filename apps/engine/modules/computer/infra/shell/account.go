package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	native "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
)

// ForGrant selects once, from the connector participant's effective commands.
// A refusal from either producer never consults the other one.
func ForGrant(commands authority.Commands, restricted func() capability.ShellSelection, lifetime context.Context, clock port.Clock) capability.ShellSelection {
	if commands != authority.FullCommands {
		return restricted()
	}
	return fullSelection(lifetime, clock, loginAccount)
}

type account struct{ name, home, shell string }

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

// Workspace commands use the same login account and inherited PATH as Full.
// Never source login files or pass the rest of the environment to Bash.
func (a account) workspaceLogin() native.Login {
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		physical, err := filepath.EvalSymlinks(dir)
		if err != nil || strings.Contains(physical, ":") {
			continue
		}
		if info, err := os.Stat(physical); err == nil && info.IsDir() {
			dirs = append(dirs, physical)
		}
	}
	return native.Login{User: a.name, Shell: a.shell, Lang: os.Getenv("LANG"), Path: strings.Join(dirs, ":"),
		GoCache: os.Getenv("GOCACHE"), GoModCache: os.Getenv("GOMODCACHE"), NPMCache: os.Getenv("npm_config_cache")}
}

func fullSelection(lifetime context.Context, clock port.Clock, lookup func(context.Context) (account, error)) capability.ShellSelection {
	return func(ctx context.Context, lease capability.Execution, in process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		if ctx == nil || lease == nil || lifetime == nil || lifetime.Err() != nil || clock == nil || !clock.Now().Before(lease.Deadline()) {
			return nil, nil, ErrUnavailable
		}
		ctx, cancel := context.WithDeadline(ctx, lease.Deadline())
		defer cancel()
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
		var snapshot port.AccessSnapshot
		var root string
		err := lease.WithSnapshot(ctx, lease.Binding().ParticipantID, func(current port.AccessSnapshot) error {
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
			action := authority.Action{Identity: lease.Binding().Identity, Operation: authority.Operation{Kind: authority.Shell, WorkspaceID: in.WorkspaceID, Write: true}}
			if err := authority.AuthorizeComputer(*p, *a, action, clock.Now()); err != nil {
				return err
			}
			participant, approval := p.Clone(), a.Clone()
			snapshot = port.AccessSnapshot{Participant: &participant, Approval: &approval}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		if snapshot.Participant == nil {
			return nil, nil, ErrUnavailable
		}
		owner, err := lookup(ctx)
		if err != nil || ctx.Err() != nil {
			return nil, nil, ErrUnavailable
		}
		if root == "" {
			root = owner.home
		}
		cwd := in.RelativeCwd
		if !filepath.IsAbs(cwd) {
			// Leave parent components intact until the filesystem follows symlinks.
			cwd = root + "/" + cwd
		}
		prepared, err := native.Full(lifetime, clock, snapshot, in, cwd, owner.shell, owner.environment(os.Environ()))
		return prepared, nil, err
	}
}
