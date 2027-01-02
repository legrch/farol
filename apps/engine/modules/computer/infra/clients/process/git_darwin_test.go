//go:build darwin && farol_native_root_scoped

package process

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Actual CLT data and Seatbelt, using disposable HOME/project only. No extra
// toolchain workspace, system-config override, external MCP or product claim.
func TestNativeCLTGitRuntimeResources(t *testing.T) {
	nativeCLTGitRuntimeResources(t, false, false, false)
}
func TestNativePinnedPythonGitHooks(t *testing.T) {
	nativeCLTGitRuntimeResources(t, true, false, false)
}
func TestNativePinnedPythonGitScopeRefusals(t *testing.T) {
	nativeCLTGitRuntimeResources(t, true, true, false)
}

// Uses installed program discovery and disposable HOME/project only. This is
// a native confinement journey, not product packaging or live MCP acceptance.
func TestNativeInstalledPythonGitHooks(t *testing.T) {
	nativeCLTGitRuntimeResources(t, true, false, true)
}
func TestNativeInstalledPythonGitScopeRefusals(t *testing.T) {
	nativeCLTGitRuntimeResources(t, true, true, true)
}
func nativeCLTGitRuntimeResources(t *testing.T, python, security, installed bool) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/shell-platform-clt-legacy.json")
	if err != nil {
		t.Fatal(err)
	}
	var declaration struct {
		GitRuntimeResources *GitRuntimeResources
		Executables         []ExecutablePin
	}
	if json.Unmarshal(raw, &declaration) != nil || declaration.GitRuntimeResources == nil {
		t.Fatal("missing checked-in resource declaration")
	}
	r := declaration.GitRuntimeResources
	if !validGitRuntime(r, declaration.Executables) {
		t.Fatal("invalid declared resources")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var hostRuntime *HostRuntimePlan
	if installed {
		hostRuntime, err = DiscoverInstalledHostRuntime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(hostRuntime.frozen.Installations) == 0 {
			t.Skip("Git native journey requires a measured Git installation")
		}
		r = &GitRuntimeResources{}
		for _, image := range hostRuntime.frozen.Installations {
			if image.Kind == "git" {
				for _, n := range hostRuntime.frozen.Nodes {
					if n.Path == image.Image {
						r.Git = ExecutablePin{n.Path, n.SHA256}
					}
				}
			}
		}
	}
	for _, pin := range r.resourceFiles() {
		f, err := (nativePlatformFacts{}).gitRuntimeFile(ctx, pin.Path)
		if err != nil || f.sha256 != pin.SHA256 || f.uid != 0 || f.links != 1 {
			t.Fatal("actual data differs", pin.Path, err)
		}
		held, err := (darwinLaunchFilesystem{}).pinGitRuntimeFile(ctx, pin)
		if err != nil {
			if held != nil {
				held.Close()
			}
			t.Fatal("resource retention refused", pin.Path, err)
		}
		defer held.Close()
		if held.recheck(ctx) != nil {
			t.Fatal("original data descriptor changed")
		}
	}
	for _, d := range r.resourceDirectories() {
		f, err := (nativePlatformFacts{}).gitRuntimeDirectory(ctx, d.Path)
		if err != nil || f.entries != strings.Join(d.Entries, "\n") || f.uid != 0 || f.platform.filesystem != "apfs" {
			t.Fatal("actual directory differs", d.Path, err)
		}
	}
	base, err := os.MkdirTemp("/private/tmp", "farol-native-clt-git-")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := os.MkdirTemp("/private/tmp", "farol-clt-git-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	denied, err := os.MkdirTemp("/private/tmp", "farol-git-denied-")
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	t.Cleanup(func() {
		if accepted {
			os.RemoveAll(base)
			os.RemoveAll(scratch)
			os.RemoveAll(denied)
		} else {
			t.Logf("retain original fixture: %s %s %s; no replay", base, scratch, denied)
		}
	})
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	identity := func(p string) authority.RootIdentity {
		info, e := os.Lstat(p)
		must(e)
		st := info.Sys().(*syscall.Stat_t)
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(st.Dev), 10),
			Inode:  strconv.FormatUint(st.Ino, 10),
		}
	}
	hash := func(p string) string {
		b, e := os.ReadFile(p)
		must(e)
		h := sha256.Sum256(b)
		return hex.EncodeToString(h[:])
	}
	project, home, linked := filepath.Join(base, "project"), filepath.Join(base, "home"), filepath.Join(base, "linked")
	for _, p := range []string{project, home, linked, filepath.Join(project, ".git"), filepath.Join(project, ".git/hooks")} {
		must(os.Mkdir(p, 0700))
	}
	must(os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Farol fixture\n\temail = fixture@example.invalid\n[init]\n\tdefaultBranch = main\n[core]\n\tuntrackedCache = true\n"), 0600))
	must(os.WriteFile(filepath.Join(project, "source.txt"), []byte("fixture\n"), 0600))
	must(os.WriteFile(filepath.Join(project, ".git/hooks/pre-commit"), []byte("#!/bin/sh\nset -eu\nproof=$(git rev-parse --git-path hook-proof)\nprintf 'hook-ran\\n' > \"$proof\"\n"), 0700))
	s, command := rootScopedFixture(t)
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.MechanismSHA256 = hash(seatbeltExecutable)
	s.Executables = []ExecutablePin{{"/bin/bash", hash("/bin/bash")}, {"/bin/sh", hash("/bin/sh")}, {"/bin/cat", hash("/bin/cat")}, r.Git}
	if python {
		s.Executables = declaration.Executables
		must(os.Mkdir(filepath.Join(project, "policies"), 0700))
		must(os.WriteFile(filepath.Join(project, "policies/commit-msg"), []byte(`#!/usr/bin/env python3
import sys
from pathlib import Path
message = Path(sys.argv[1]).read_text().splitlines()[0]
if not message.startswith('fixture: '):
    print('fixture-python-message-rejected', file=sys.stderr)
    raise SystemExit(1)
`), 0700))
		must(os.Symlink("../../policies/commit-msg", filepath.Join(project, ".git/hooks/commit-msg")))
		must(os.WriteFile(filepath.Join(project, ".git/hooks/pre-commit"), []byte(`#!/usr/bin/env python3
import sys, json, hashlib, subprocess
from pathlib import Path
if Path('source.txt').read_text() != 'fixture\n':
    print('fixture-python-pre-commit-rejected', file=sys.stderr)
    raise SystemExit(1)
assert json.loads('{"verified":true}')['verified']
assert hashlib.sha256(b'fixture').hexdigest()
proof = subprocess.check_output(['git','rev-parse','--git-path','hook-proof'], text=True).strip()
Path(proof).write_text('hook-ran\n')
`), 0700))
	} else {
		r = cloneGitRuntime(r)
		r.Python = nil
	}
	s.UserGitSettings = true
	s.Snapshot.Approval.Workspaces[0].GitHistoryApproved = true
	s.GitRuntimeResources = r
	if installed {
		s.GitRuntimeResources = nil
		s.HostRuntime = hostRuntime
		s.Login = Login{
			User:  "fixture",
			Shell: "/bin/bash",
			Path:  os.Getenv("PATH"),
		}
		raw, e := os.ReadFile("../../../../../../../tooling/shell-platform.json")
		must(e)
		var base struct {
			Executables []ExecutablePin
		}
		must(json.Unmarshal(raw, &base))
		s.Executables = base.Executables
	}
	s.RootVolumeOnly = true
	s.Snapshot.Participant.Grant.Workspaces[0].Root = base
	s.Snapshot.Approval.Workspaces[0].Root = base
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(base)
	command.Root, command.Cwd, command.RootIdentity = base, project, identity(base)
	command.Executable, command.ExecutableSHA256 = "/bin/bash", s.Executables[0].SHA256
	script := "set -eu\ngit=\"$1\"\nlinked=\"$2\"\n\"$git\" init -q\nattributes=$(\"$git\" check-attr diff -- fixture.swift)\ntest \"$attributes\" = \"fixture.swift: diff: swift\"\ntest \"$(\"$git\" config --get init.defaultBranch)\" = main\ntest -f .git/hooks/pre-push.sample\n\"$git\" add source.txt\n\"$git\" commit -qm 'fixture: verify CLT runtime resources'\ntest \"$(cat .git/hook-proof)\" = hook-ran\ntest \"$(\"$git\" log -1 --format=%s)\" = 'fixture: verify CLT runtime resources'\nstatus=$(\"$git\" status --porcelain)\ntest -z \"$status\"\n\"$git\" worktree add -q -b linked \"$linked\"\nprintf 'linked\\n' > \"$linked/linked.txt\"\n\"$git\" -C \"$linked\" add linked.txt\n\"$git\" -C \"$linked\" commit -qm 'fixture: verify CLT linked worktree'\nstatus=$(\"$git\" -C \"$linked\" status --porcelain)\ntest -z \"$status\"\ntest \"$(cat .git/worktrees/linked/hook-proof)\" = hook-ran\nprintf 'git-resource-journey-completed\\n'\n"
	if installed {
		script = strings.Replace(script, `attributes=$("$git" check-attr diff -- fixture.swift)
test "$attributes" = "fixture.swift: diff: swift"
`, "", 1)
	}
	if python {
		script = strings.Replace(script, `"$git" add source.txt`, `"$git" add source.txt policies`, 1)
		negative := `
head=$(git rev-parse HEAD)
if result=$(git commit --allow-empty -qm invalid 2>&1); then exit 71; else test "$?" = 1; fi
test "$result" = fixture-python-message-rejected
test "$(git rev-parse HEAD)" = "$head"
printf 'rejected\n' > source.txt
if result=$(git commit --allow-empty -qm 'fixture: must reject pre-commit' 2>&1); then exit 72; else test "$?" = 1; fi
test "$result" = fixture-python-pre-commit-rejected
test "$(git rev-parse HEAD)" = "$head"
printf 'fixture\n' > source.txt
`
		script = strings.Replace(script, "printf 'git-resource-journey-completed", negative+"\nprintf 'git-resource-journey-completed", 1)
	}
	if security {
		script = strings.Replace(script, `"$git" add source.txt policies`, `"$git" add source.txt policies foreign-hook foreign-interpreter foreign-dependency`, 1)
		must(os.WriteFile(filepath.Join(denied, "canary"), []byte("denied-unchanged\n"), 0600))
		must(os.WriteFile(filepath.Join(denied, "commit-msg"), []byte("#!/bin/sh\nexit 0\n"), 0700))
		pythonImage := pythonRuntimeImage
		if installed {
			pythonImage, err = exec.LookPath("python3")
			must(err)
		}
		image, e := os.ReadFile(pythonImage)
		must(e)
		must(os.WriteFile(filepath.Join(denied, "python3"), image, 0700))
		must(os.WriteFile(filepath.Join(denied, "forbidden.py"), []byte("verified=True\n"), 0600))
		must(os.WriteFile(filepath.Join(denied, "config"), []byte("[farol]\n deniedProof = must-not-read\n"), 0600))
		for _, name := range []string{"foreign-hook", "foreign-interpreter", "foreign-dependency"} {
			must(os.Mkdir(filepath.Join(project, name), 0700))
		}
		must(os.Symlink(filepath.Join(denied, "commit-msg"), filepath.Join(project, "foreign-hook/commit-msg")))
		must(os.WriteFile(filepath.Join(project, "foreign-interpreter/commit-msg"), []byte("#!"+filepath.Join(denied, "python3")+"\nraise SystemExit(0)\n"), 0700))
		must(os.WriteFile(filepath.Join(project, "foreign-dependency/commit-msg"), []byte("#!/usr/bin/env python3\nimport sys\nsys.path.insert(0,"+strconv.Quote(denied)+")\nimport forbidden\n"), 0700))
		negative := `
head=$(git rev-parse HEAD)
if result=$(python3 -c 'import socket; s=socket.socket(); s.connect(("127.0.0.1", __FAROL_NETWORK_PORT__))' 2>&1); then exit 83; else test "$?" = 1; fi
case "$result" in *"Operation not permitted"*) ;; *) exit 84;; esac
for hooks in foreign-hook foreign-interpreter foreign-dependency; do
    if result=$("$PWD/$hooks/commit-msg" .git/COMMIT_EDITMSG 2>&1); then exit 73; else code=$?; fi
    if test "$hooks" = foreign-dependency; then test "$code" = 1; else test "$code" = 126; fi
    case "$hooks:$result" in
        foreign-hook:*"Operation not permitted"*|foreign-interpreter:*"Operation not permitted"*|foreign-dependency:*"ModuleNotFoundError"*) ;;
        *) printf '%s\n' "$result" >&2; exit 74 ;;
    esac
    test "$(git rev-parse HEAD)" = "$head"
done
git config --local include.path "$3/config"
if result=$(git config --get farol.deniedProof 2>&1); then exit 75; else test "$?" = 128; fi
case "$result" in *"Operation not permitted"*) ;; *) exit 80;; esac
if result=$(/bin/cat "$3/config" 2>&1); then exit 78; else test "$?" = 1; fi
case "$result" in *"Operation not permitted"*) ;; *) exit 79;; esac
# The rejected include blocks ordinary Git reads too; inspect the owned ref
# directly instead of suppressing configuration to recover a Git command.
test "$(/bin/cat .git/refs/heads/main)" = "$head"
if result=$(/bin/cat "$3/canary" 2>&1); then exit 76; else test "$?" = 1; fi
case "$result" in *"Operation not permitted"*) ;; *) exit 77;; esac
`
		script = strings.Replace(script, "printf 'git-resource-journey-completed", negative+"\nprintf 'git-resource-journey-completed", 1)
	}
	if security {
		listener, e := net.Listen("tcp4", "127.0.0.1:0")
		must(e)
		defer listener.Close()
		script = strings.ReplaceAll(script, "__FAROL_NETWORK_PORT__", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	}
	command.Args, command.Write = []string{"-c", script, "fixture", r.Git.Path, linked, denied}, true
	command.Environment = seatbeltEnvironment(s, true)
	if security {
		// Existing root-scoped policy refuses preparation when an old explicit
		// exclusion overlaps the selected root. Do not silently discard it.
		excluded := s
		approval := s.Snapshot.Approval.Clone()
		approval.ExcludedPaths = append(approval.ExcludedPaths, authority.Exclusion{
			WorkspaceID: s.WorkspaceID,
			Path:        filepath.Join(home, ".ssh"),
		})
		excluded.Snapshot.Approval = &approval
		if _, err := compileSeatbelt(excluded, command); err == nil {
			t.Fatal("explicit exclusion discarded")
		}
	}
	plan, err := compileSeatbelt(s, command)
	must(err)
	policy, err := NewSeatbelt(s, &confinementEvidenceDouble{})
	must(err)
	bound, err := policy.bind(command)
	must(err)
	launch, err := selectedLaunch(policy, bound)
	must(err)
	measurement, err := retainLaunch(ctx, bound, launch)
	must(err)
	defer measurement.Close()
	must(measurement.Recheck(ctx))
	args := append(append(append([]string(nil), plan.arguments...), command.Executable), command.Args...)
	child := exec.Command(seatbeltExecutable, args...)
	child.Env, child.Dir, child.WaitDelay = command.Environment, project, time.Second
	var stdout, stderr bytes.Buffer
	out, diagnostic := &drainWitness{writer: &stdout}, &drainWitness{writer: &stderr}
	child.Stdout, child.Stderr = out, diagnostic
	must(configure(child))
	must(child.Start())
	t.Logf("one scoped native journey: pid=%d GitSHA256=%s profileSHA256=%s", child.Process.Pid, r.Git.SHA256, plan.digest)
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("original journey failed: %v; stderr=%s", err, stderr.String())
		}
	case <-time.After(25 * time.Second):
		stop := child.Process.Kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		t.Fatalf("original child unconfirmed; exact-root stop=%v; retain fixture", stop)
	}
	if !out.drained() || !diagnostic.drained() || stdout.String() != "git-resource-journey-completed\n" || stderr.Len() != 0 {
		t.Fatal("terminal/output mismatch", stdout.String(), stderr.String())
	}
	ref, err := os.ReadFile(filepath.Join(project, ".git/refs/heads/main"))
	must(err)
	linkedRef, err := os.ReadFile(filepath.Join(project, ".git/refs/heads/linked"))
	must(err)
	if len(strings.TrimSpace(string(ref))) != 40 || len(strings.TrimSpace(string(linkedRef))) != 40 || bytes.Equal(ref, linkedRef) {
		t.Fatal("refs did not confirm both commits")
	}
	must(measurement.Recheck(ctx))
	if security {
		actual, err := os.ReadFile(filepath.Join(denied, "canary"))
		must(err)
		if string(actual) != "denied-unchanged\n" {
			t.Fatal("outside canary changed")
		}
		t.Log("connection to an owned live loopback listener, preparation with explicit exclusions, direct outside hook symlink/interpreter/dependency execution and configuration/file reads refused; HEAD and canary unchanged; Git skipping inaccessible hooks is not certified")
	}
	accepted = true
	t.Log("selected runtime templates, ordinary synthetic HOME config, hooks, init/commit/log/worktree and root/output terminal passed; no live MCP or arbitrary descendant claim")
}

// One synthetic coding journey under the actual root-scoped compiler. The
// trusted fixture explicitly approves the Xcode Git installation and a private
// HOME containing only its synthetic Git identity. It never reads the owner's
// HOME/configuration or runs a connector. Root exit and pipe EOF are measured;
// arbitrary descendant settlement and production Qualification remain separate.
func TestNativeRootScopedBashGit(t *testing.T) {
	const gitPath = "/Applications/Xcode.app/Contents/Developer/usr/bin/git"
	const gitRoot = "/Applications/Xcode.app/Contents/Developer/usr"
	base, err := os.MkdirTemp("/private/tmp", "farol-native-git-")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := os.MkdirTemp("/private/tmp", "farol-git-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	t.Cleanup(func() {
		if !accepted {
			t.Logf("retain original Git fixture: %s %s; no replay", base, scratch)
			return
		}
		for _, path := range []string{base, scratch} {
			if err := os.RemoveAll(path); err != nil {
				t.Error(err)
			}
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		must(err)
		id := info.Sys().(*syscall.Stat_t)
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(id.Dev), 10),
			Inode:  strconv.FormatUint(id.Ino, 10),
		}
	}
	hash := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		must(err)
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	root, home, linked := filepath.Join(base, "project"), filepath.Join(base, "home"), filepath.Join(base, "linked")
	for _, dir := range []string{root, home, linked, filepath.Join(root, "template"), filepath.Join(root, "template/hooks")} {
		must(os.Mkdir(dir, 0700))
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		must(os.WriteFile(path, []byte(content), mode))
	}
	write(filepath.Join(home, ".gitconfig"), "[user]\n\tname = Farol fixture\n\temail = fixture@example.invalid\n[init]\n\ttemplateDir = "+filepath.Join(root, "template")+"\n", 0600)
	write(filepath.Join(home, "system.gitconfig"), "[advice]\n\tdetachedHead = false\n", 0600)
	write(filepath.Join(root, "template/hooks/pre-commit"), "#!/bin/sh\nset -eu\nproof=$(git rev-parse --git-path hook-proof)\nprintf 'hook-ran\\n' > \"$proof\"\n", 0700)
	write(filepath.Join(root, "source.txt"), "before\n", 0600)
	write(filepath.Join(root, ".env"), "SYNTHETIC_PROJECT_VALUE=local\n", 0600)
	write(filepath.Join(root, "test.sh"), "#!/bin/bash\nset -eu\ntest \"$(cat source.txt)\" = after\nprintf 'test-passed\\n'\n", 0700)
	write(filepath.Join(root, ".gitignore"), "template/\n", 0600)
	s, command := rootScopedFixture(t)
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.MechanismSHA256 = hash(seatbeltExecutable)
	s.Executables = nil
	for _, path := range []string{"/bin/bash", "/bin/sh", "/bin/cat", gitPath} {
		s.Executables = append(s.Executables, ExecutablePin{
			Path:   path,
			SHA256: hash(path),
		})
	}
	s.Snapshot.Participant.Grant.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
	for name, path := range map[string]string{
		"home":      home,
		"git-tools": gitRoot,
	} {
		addRootScope(&s, name, path, authority.ReadAccess)
		s.Snapshot.Approval.Workspaces[len(s.Snapshot.Approval.Workspaces)-1].RootIdentity = identity(path)
	}
	addRootScope(&s, "linked", linked, authority.WriteAccess)
	s.Snapshot.Approval.Workspaces[len(s.Snapshot.Approval.Workspaces)-1].RootIdentity = identity(linked)
	command.Root, command.Cwd, command.RootIdentity = root, root, identity(root)
	command.Executable, command.ExecutableSHA256 = "/bin/bash", s.Executables[0].SHA256
	const script = `set -eu
export GIT_CONFIG_SYSTEM="$HOME/system.gitconfig"
git="$1"
linked="$2"
"$git" init -q --initial-branch=fixture
test "$("$git" config --get user.name)" = 'Farol fixture'
printf 'after\n' > source.txt
/bin/bash ./test.sh
"$git" add .gitignore .env source.txt test.sh
"$git" commit -qm 'fixture: verify scoped coding commands'
test "$(cat .git/hook-proof)" = hook-ran
status=$("$git" status --porcelain)
test -z "$status"
printf 'commit='
"$git" rev-parse --verify HEAD
"$git" worktree add -q -b linked "$linked"
printf 'linked change\n' > "$linked/linked-note.txt"
"$git" -C "$linked" add linked-note.txt
"$git" -C "$linked" commit -qm 'fixture: verify linked worktree'
status=$("$git" -C "$linked" status --porcelain)
test -z "$status"
test "$(cat .git/worktrees/linked/hook-proof)" = hook-ran
printf 'linked='
"$git" -C "$linked" rev-parse --verify HEAD
printf 'git-journey-completed\n'
`
	command.Args, command.Input, command.Write = []string{"-c", script, "fixture", gitPath, linked}, nil, true
	command.Environment = seatbeltEnvironment(s, true)
	plan, err := compileSeatbelt(s, command)
	must(err)
	arguments := append(append(append([]string(nil), plan.arguments...), command.Executable), command.Args...)
	child := exec.Command(seatbeltExecutable, arguments...)
	child.Env, child.Dir, child.WaitDelay = command.Environment, root, time.Second
	var out, diagnostic bytes.Buffer
	stdout, stderr := &drainWitness{writer: &out}, &drainWitness{writer: &diagnostic}
	child.Stdout, child.Stderr = stdout, stderr
	must(configure(child))
	must(child.Start())
	t.Logf("one native coding attempt: gitSHA256=%s profileSHA256=%s retainedPID=%d", s.Executables[3].SHA256, plan.digest, child.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("original coding child exited unsuccessfully: %v; diagnostic=%s", err, diagnostic.String())
		}
	case <-time.After(15 * time.Second):
		stopErr := child.Process.Kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		t.Fatalf("original coding attempt unconfirmed; exact-root stop=%v; retain evidence", stopErr)
	}
	if !stdout.drained() || !stderr.drained() {
		t.Fatal("original output EOF/copies unavailable")
	}
	ref, err := os.ReadFile(filepath.Join(root, ".git/refs/heads/fixture"))
	must(err)
	commit := strings.TrimSpace(string(ref))
	digest, err := hex.DecodeString(commit)
	must(err)
	if len(digest) != 20 && len(digest) != 32 {
		t.Fatal("invalid independently read commit identity")
	}
	linkedRef, err := os.ReadFile(filepath.Join(root, ".git/refs/heads/linked"))
	must(err)
	linkedCommit := strings.TrimSpace(string(linkedRef))
	linkedDigest, err := hex.DecodeString(linkedCommit)
	must(err)
	if len(linkedDigest) != len(digest) || linkedCommit == commit {
		t.Fatal("linked worktree did not produce its independent commit")
	}
	if out.String() != "test-passed\ncommit="+commit+"\nlinked="+linkedCommit+"\ngit-journey-completed\n" {
		t.Fatalf("coding journey did not reach its exact terminal: %q", out.String())
	}
	for path, expected := range map[string]string{
		"source.txt":      "after\n",
		".git/hook-proof": "hook-ran\n",
		".env":            "SYNTHETIC_PROJECT_VALUE=local\n",
	} {
		data, err := os.ReadFile(filepath.Join(root, path))
		must(err)
		if string(data) != expected {
			t.Fatalf("independent file readback differs: %s", path)
		}
	}
	accepted = true
	t.Logf("Bash edit/test, ordinary Git configuration, hook and local commit passed: %s; no external Shell or arbitrary-tree cleanup claim", commit)
}

// Select this test explicitly in the native lane. One disposable synthetic
// HOME/repository uses CLT Git through the actual root-scoped compiler, ordinary
// config includes and real template hooks. No owner HOME, config override,
// signing bypass, connector, installed acceptance or process-tree claim.
func TestNativeRootScopedOrdinaryGitWorkflow(t *testing.T) {
	nativeRootScopedOrdinaryGitWorkflow(t, false)
}

func TestNativeRootScopedPythonSymlinkGitHook(t *testing.T) {
	nativeRootScopedOrdinaryGitWorkflow(t, true)
}

func nativeRootScopedOrdinaryGitWorkflow(t *testing.T, pythonHook bool) {
	const gitRoot = "/Library/Developer/CommandLineTools"
	const gitPath = gitRoot + "/usr/bin/git"
	base, err := os.MkdirTemp("/private/tmp", "farol-ordinary-git-")
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	var scratch string
	t.Cleanup(func() {
		if !accepted || t.Failed() {
			t.Logf("retain original ordinary Git fixture: %s %s; no replay", base, scratch)
			return
		}
		for _, path := range []string{base, scratch} {
			if err := os.RemoveAll(path); err != nil {
				t.Error(err)
			}
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	scratch, err = os.MkdirTemp("/private/tmp", "farol-ordinary-git-scratch-")
	must(err)
	identity := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		must(err)
		id, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("native filesystem identity unavailable")
		}
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(id.Dev), 10),
			Inode:  strconv.FormatUint(id.Ino, 10),
		}
	}
	hash := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		must(err)
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		must(os.WriteFile(path, []byte(content), mode))
	}
	root, home := filepath.Join(base, "project"), filepath.Join(base, "home")
	template := filepath.Join(home, "template")
	for _, dir := range []string{root, filepath.Join(home, "config"), filepath.Join(template, "hooks")} {
		must(os.MkdirAll(dir, 0700))
	}
	// Git follows the ordinary HOME lookup and relative include resolution.
	// System config is neither replaced nor suppressed; a signing requirement
	// or an ungranted external include must fail this attempt rather than bypass it.
	write(filepath.Join(home, ".gitconfig"), "[include]\n\tpath = config/ordinary.gitconfig\n", 0600)
	write(filepath.Join(home, "config/ordinary.gitconfig"), "[init]\n\tdefaultBranch = fixture\n\ttemplateDir = "+template+"\n[farol]\n\tglobalproof = global-include\n", 0600)
	write(filepath.Join(template, "hooks/pre-commit"), `#!/bin/sh
set -eu
git diff --cached --check
/bin/sh ./test.sh > /dev/null
printf 'pre-commit\n' >> "$(git rev-parse --git-path hook-proof)"
`, 0700)
	write(filepath.Join(template, "hooks/commit-msg"), `#!/bin/sh
set -eu
IFS= read -r subject < "$1"
test "$subject" = 'fixture: ordinary native Git workflow'
printf 'commit-msg\n' >> "$(git rev-parse --git-path hook-proof)"
`, 0700)
	write(filepath.Join(template, "hooks/post-commit"), `#!/bin/sh
set -eu
printf 'post-commit\n' >> "$(git rev-parse --git-path hook-proof)"
`, 0700)
	if pythonHook {
		// A synthetic equivalent of the symlinked env/Python hook. CLT is
		// explicitly read-approved by this fixture below; no implicit grant
		// of an installed owner's system interpreter is asserted.
		must(os.MkdirAll(filepath.Join(root, ".git/hooks"), 0700))
		must(os.MkdirAll(filepath.Join(root, ".git/policies"), 0700))
		write(filepath.Join(root, ".git/policies/commit-msg"), `#!/usr/bin/env python3
import sys
from pathlib import Path
subject = Path(sys.argv[1]).read_text().splitlines()[0]
if subject != 'fixture: ordinary native Git workflow':
    raise SystemExit(1)
with Path('.git/hook-proof').open('a') as proof:
    proof.write('commit-msg\n')
`, 0700)
		must(os.Symlink("../policies/commit-msg", filepath.Join(root, ".git/hooks/commit-msg")))
	}
	write(filepath.Join(root, "source.txt"), "before\n", 0600)
	write(filepath.Join(root, "test.sh"), `#!/bin/sh
set -eu
value=$(/bin/cat source.txt)
if test "$value" != after; then
    printf 'project-FAIL\n'
    exit 1
fi
printf 'project-PASS\n'
`, 0700)

	s, command := rootScopedFixture(t)
	s.UserGitSettings = true
	s.Snapshot.Approval.Workspaces[0].GitHistoryApproved = true
	s.RootVolumeOnly = true
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.MechanismSHA256 = hash(seatbeltExecutable)
	s.Executables = nil
	for _, path := range []string{"/bin/bash", "/bin/sh", "/bin/cat", gitPath, "/usr/bin/env"} {
		s.Executables = append(s.Executables, ExecutablePin{
			Path:   path,
			SHA256: hash(path),
		})
	}
	s.Snapshot.Participant.Grant.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
	for _, grant := range []struct {
		name string
		path string
	}{{"home", home}, {"clt", gitRoot}} {
		addRootScope(&s, grant.name, grant.path, authority.ReadAccess)
		s.Snapshot.Approval.Workspaces[len(s.Snapshot.Approval.Workspaces)-1].RootIdentity = identity(grant.path)
	}
	command.Root, command.Cwd, command.RootIdentity = root, root, identity(root)
	command.Executable, command.ExecutableSHA256 = "/bin/bash", s.Executables[0].SHA256
	const script = `set -eu
[[ "$PWD" = "$2" && "$HOME" = "$3" && "$TMPDIR" = "$4" ]] || exit 91
git="$1"
"$git" init -q
branch=$("$git" symbolic-ref --short HEAD)
test "$branch" = fixture
global=$("$git" config --show-origin --get farol.globalproof)
test "$global" = "$(printf 'file:%s/config/ordinary.gitconfig\tglobal-include' "$HOME")"
"$git" config --local user.name 'Farol fixture'
"$git" config --local user.email fixture@example.invalid
printf '[farol]\n\trepoproof = repo-include\n' > .git/workflow.config
"$git" config --local include.path workflow.config
repo=$("$git" config --show-origin --get farol.repoproof)
test "$repo" = "$(printf 'file:.git/workflow.config\trepo-include')"
status=$("$git" status --porcelain=v1 --untracked-files=all)
test "$status" = "$(printf '?? source.txt\n?? test.sh')"
"$git" add source.txt test.sh
status=$("$git" status --porcelain=v1)
test "$status" = "$(printf 'A  source.txt\nA  test.sh')"
# Only this expected, deterministic project failure continues. A Git/policy
# refusal, signal or unknown outcome exits the original child without a retry.
if failed=$(/bin/bash ./test.sh); then
    printf 'broken project unexpectedly passed\n' >&2
    exit 92
else
    code=$?
    test "$code" = 1
    test "$failed" = project-FAIL
fi
printf '%s\n' "$failed"
printf 'after\n' > source.txt
status=$("$git" status --porcelain=v1)
test "$status" = "$(printf 'AM source.txt\nA  test.sh')"
diff=$("$git" diff -- source.txt)
case "$diff" in
    *"$(printf '\n-before\n+after')") ;;
    *) printf 'working diff unavailable\n' >&2; exit 93 ;;
esac
printf 'working-diff-verified\n'
/bin/sh ./test.sh
"$git" add source.txt test.sh
staged=$("$git" diff --cached -- source.txt)
case "$staged" in
    *"$(printf '\n+after')") ;;
    *) printf 'staged diff unavailable\n' >&2; exit 94 ;;
esac
printf 'staged-diff-verified\n'
"$git" commit -qm 'fixture: ordinary native Git workflow'
test "$(/bin/cat .git/hook-proof)" = "$(printf 'pre-commit\ncommit-msg\npost-commit')"
status=$("$git" status --porcelain=v1 --untracked-files=all)
test -z "$status"
subject=$("$git" log -1 --format=%s)
test "$subject" = 'fixture: ordinary native Git workflow'
author=$("$git" log -1 --format='%an <%ae>')
test "$author" = 'Farol fixture <fixture@example.invalid>'
printf 'commit='
"$git" log -1 --format=%H
printf 'ordinary-git-workflow-completed\n'
`
	command.Args = []string{"--noprofile", "--norc", "-c", script, "fixture", gitPath, root, home, scratch}
	command.Input, command.Write = nil, true
	command.Environment = seatbeltEnvironment(s, true)
	for _, entry := range command.Environment {
		if strings.HasPrefix(entry, "GIT_CONFIG_") {
			t.Fatal("ordinary Git fixture acquired a config environment override")
		}
	}
	plan, err := compileSeatbelt(s, command)
	must(err)
	if len(plan.roots) != 3 || !hasParameterRule(plan, "allow file-write*", "subpath", root) ||
		!hasParameterRule(plan, "allow file-read*", "subpath", home) ||
		!hasParameterRule(plan, "allow file-read*", "subpath", gitRoot) ||
		hasParameterRule(plan, "allow file-write*", "subpath", home) ||
		hasParameterRule(plan, "allow file-write*", "subpath", gitRoot) ||
		hasParameterRule(plan, "allow file-read*", "subpath", base) || !strings.Contains(plan.source, "(deny network*)") {
		t.Fatal("ordinary Git fixture lost its explicit root/network contract")
	}
	// Private disposable evidence survives any failed or unknown original attempt.
	write(filepath.Join(base, "profile.sb"), plan.source, 0600)
	write(filepath.Join(base, "workflow.bash"), script, 0600)
	arguments := append(append(append([]string(nil), plan.arguments...), command.Executable), command.Args...)
	child := exec.Command(seatbeltExecutable, arguments...)
	child.Env, child.Dir, child.WaitDelay = command.Environment, root, time.Second
	var out, diagnostic ordinaryGitOutput
	stdout, stderr := &drainWitness{writer: &out}, &drainWitness{writer: &diagnostic}
	child.Stdout, child.Stderr = stdout, stderr
	must(configure(child))
	must(child.Start())
	t.Logf("one ordinary Git attempt: tree=%s scratch=%s git=%s gitSHA256=%s mechanismSHA256=%s profileSHA256=%s retainedPID=%d",
		base, scratch, gitPath, s.Executables[3].SHA256, s.MechanismSHA256, plan.digest, child.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		write(filepath.Join(base, "stdout.snapshot"), out.String(), 0600)
		write(filepath.Join(base, "stderr.snapshot"), diagnostic.String(), 0600)
		if err != nil {
			t.Fatalf("original ordinary Git child failed: %v; diagnostic=%s", err, diagnostic.String())
		}
	case <-time.After(15 * time.Second):
		// Stop only the exact retained root. No PID/group discovery or replay.
		stopErr := child.Process.Kill()
		select {
		case <-done:
			write(filepath.Join(base, "stdout.snapshot"), out.String(), 0600)
			write(filepath.Join(base, "stderr.snapshot"), diagnostic.String(), 0600)
		case <-time.After(2 * time.Second):
		}
		t.Fatalf("ordinary Git outcome unconfirmed; exact-root stop=%v; retain evidence", stopErr)
	}
	if out.truncated || diagnostic.truncated {
		t.Fatal("ordinary Git output exceeded the bounded snapshot; retain partial evidence")
	}
	if !stdout.drained() || !stderr.drained() {
		t.Fatal("original ordinary Git output EOF/copies unavailable")
	}
	ref, err := os.ReadFile(filepath.Join(root, ".git/refs/heads/fixture"))
	must(err)
	commit := strings.TrimSpace(string(ref))
	digest, err := hex.DecodeString(commit)
	must(err)
	if len(digest) != 20 && len(digest) != 32 {
		t.Fatal("invalid independently read commit identity")
	}
	expected := "project-FAIL\nworking-diff-verified\nproject-PASS\nstaged-diff-verified\ncommit=" + commit + "\nordinary-git-workflow-completed\n"
	if out.String() != expected {
		t.Fatalf("ordinary Git journey did not reach its exact terminal: %q", out.String())
	}
	for path, expected := range map[string]string{
		"source.txt":           "after\n",
		".git/HEAD":            "ref: refs/heads/fixture\n",
		".git/workflow.config": "[farol]\n\trepoproof = repo-include\n",
		".git/hook-proof":      "pre-commit\ncommit-msg\npost-commit\n",
	} {
		data, err := os.ReadFile(filepath.Join(root, path))
		must(err)
		if string(data) != expected {
			t.Fatalf("independent synthetic file readback differs: %s", path)
		}
	}
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit"} {
		path := filepath.Join(root, ".git/hooks", name)
		info, err := os.Lstat(path)
		must(err)
		if pythonHook && name == "commit-msg" {
			target, err := os.Readlink(path)
			must(err)
			if target != "../policies/commit-msg" || hash(path) != hash(filepath.Join(root, ".git/policies/commit-msg")) {
				t.Fatal("Python hook link or target differs")
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || hash(path) != hash(filepath.Join(template, "hooks", name)) {
			t.Fatalf("actual Git hook differs from executable synthetic template: %s", name)
		}
	}
	accepted = true
	t.Logf("synthetic CLT Git init/status/diff/add/commit/log, config includes, hooks and project FAIL/fix/PASS verified: %s; root exit and EOF only; no installed acceptance or descendant-settlement claim", commit)
}

// Each stream has one os/exec copier. Read only after that original Wait
// returns; truncation preserves bounded partial evidence and never passes.
type ordinaryGitOutput struct {
	bytes.Buffer
	truncated bool
}

func (out *ordinaryGitOutput) Write(data []byte) (int, error) {
	const limit = 64 * 1024
	n := len(data)
	if remaining := limit - out.Len(); len(data) > remaining {
		data = data[:remaining]
		out.truncated = true
	}
	_, _ = out.Buffer.Write(data)
	return n, nil
}

// Synthetic HOME only, through the actual Seatbelt compiler and kernel. This
// proves four read-only literals, not live Git/connector or owner config access.
func TestNativeRootScopedUserGitSettings(t *testing.T) {
	for _, approved := range []bool{false, true} {
		if !t.Run(strconv.FormatBool(approved), func(t *testing.T) {
			base, err := os.MkdirTemp("/private/tmp", "farol-git-settings-")
			if err != nil {
				t.Fatal(err)
			}
			scratch, err := os.MkdirTemp("/private/tmp", "farol-git-settings-scratch-")
			if err != nil {
				t.Fatal(err)
			}
			accepted := false
			t.Cleanup(func() {
				if accepted {
					_ = os.RemoveAll(base)
					_ = os.RemoveAll(scratch)
				} else {
					t.Logf("retain disposable native evidence: %s %s", base, scratch)
				}
			})
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			identity := func(name string) authority.RootIdentity {
				var s syscall.Stat_t
				must(syscall.Lstat(name, &s))
				return authority.RootIdentity{
					Device: strconv.FormatUint(uint64(s.Dev), 10),
					Inode:  strconv.FormatUint(s.Ino, 10),
				}
			}
			hash := func(name string) string {
				raw, err := os.ReadFile(name)
				must(err)
				digest := sha256.Sum256(raw)
				return hex.EncodeToString(digest[:])
			}
			home, root := filepath.Join(base, "home"), filepath.Join(base, "workspace")
			must(os.MkdirAll(filepath.Join(home, ".config/git"), 0700))
			must(os.Mkdir(root, 0700))
			probe := rootScopedProbe{
				Reads:  map[string]string{},
				Writes: map[string]string{},
			}
			original := map[string]string{}
			for _, name := range []string{".gitconfig", ".config/git/config", ".config/git/ignore", ".config/git/attributes", "private.txt", ".config/git/unapproved"} {
				file := filepath.Join(home, name)
				must(os.WriteFile(file, []byte("synthetic Git settings fixture\n"), 0600))
				probe.Reads[name], probe.Writes[name], original[name] = file, file, hash(file)
			}
			image, err := os.Executable()
			must(err)
			image, err = filepath.EvalSymlinks(image)
			must(err)
			s, command := rootScopedFixture(t)
			s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
			s.MechanismSHA256 = hash(seatbeltExecutable)
			s.Executables = []ExecutablePin{{Path: image, SHA256: hash(image)}}
			s.UserGitSettings = approved
			s.Snapshot.Approval.Workspaces[0].GitHistoryApproved = approved
			s.Snapshot.Approval.Workspaces[0].Root = root
			s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
			s.Snapshot.Participant.Grant.Workspaces[0].Root = root
			command.Root, command.Cwd, command.RootIdentity = root, root, identity(root)
			command.Executable, command.ExecutableSHA256 = image, s.Executables[0].SHA256
			command.Environment = seatbeltEnvironment(s, command.Write)
			plan, err := compileSeatbelt(s, command)
			must(err)
			payload, err := json.Marshal(probe)
			must(err)
			args := append(append([]string(nil), plan.arguments...), image, "-test.run=^TestNativeRootScopedProbeHelper$", "--", string(payload))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, seatbeltExecutable, args...)
			child.Env, child.Dir, child.WaitDelay = command.Environment, root, time.Second
			var stdout, stderr bytes.Buffer
			child.Stdout, child.Stderr = &stdout, &stderr
			if err := child.Run(); err != nil {
				t.Fatalf("native result unconfirmed; no retry: %v %s", err, stderr.String())
			}
			var observed rootScopedProbeResult
			must(json.Unmarshal(stdout.Bytes(), &observed))
			for name, file := range probe.Reads {
				want := "denied"
				if approved && name != "private.txt" && name != ".config/git/unapproved" {
					want = original[name]
				}
				if observed.Reads[name] != want || observed.Writes[name] != "denied" || hash(file) != original[name] {
					t.Fatalf("Git literal %s: read %q want %q, write %q", name, observed.Reads[name], want, observed.Writes[name])
				}
			}
			accepted = true
		}) {
			return
		}
	}
}
