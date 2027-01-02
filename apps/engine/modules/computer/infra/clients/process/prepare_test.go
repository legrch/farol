//go:build darwin && farol_native_root_scoped && farol_native_process

package process

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// One fresh, disposable compiler/transport witness: this test binary as the
// watchdog, started from its own measured pin as production does, the engine's
// decoder and Child supervise a root-scoped Bash command. No public constructor,
// permissive Qualification, production activation or descendant settlement.
// Select ONLY this test under a fresh native-lane grant.
func TestNativeRootScopedSupervisorBash(t *testing.T) {
	nativeRootScopedSupervisorBash(t, false)
}

// Fresh disposable command: the declared sleep image must run under the actual
// compiler before one cancellation through the retained supervisor. No replay
// of the owner's exited canary or claim about its historical UNKNOWN.
func TestNativeRootScopedPinnedSleepCancellation(t *testing.T) {
	nativeRootScopedSupervisorBash(t, true)
}

func nativeRootScopedSupervisorBash(t *testing.T, cancelSleep bool) {
	base, err := os.MkdirTemp("/private/tmp", "farol-supervised-bash-")
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	var scratch string
	var f *watchdogTransport
	t.Cleanup(func() {
		// Registered before newWatchdogTransport: its exact IPC/Wait cleanup runs
		// first. A partial snapshot is evidence, never completion or permission
		// to signal a PID, retry dispatch, or remove an unresolved synthetic tree.
		if !accepted || t.Failed() {
			if f != nil && f.observed != nil {
				f.observed.mutex.Lock()
				stdout := append([]byte(nil), f.observed.stdout...)
				stderr := append([]byte(nil), f.observed.stderr...)
				f.observed.mutex.Unlock()
				for name, data := range map[string][]byte{
					"stdout.snapshot": stdout,
					"stderr.snapshot": stderr,
				} {
					if writeErr := os.WriteFile(filepath.Join(base, name), data, 0600); writeErr != nil {
						t.Error("retain synthetic output snapshot:", writeErr)
					}
				}
				observation, readErr := f.observed.Read(context.Background(), process.Window{})
				if readErr == nil {
					raw, marshalErr := json.MarshalIndent(observation, "", "  ")
					if marshalErr != nil {
						t.Error("encode synthetic observation snapshot:", marshalErr)
					} else if writeErr := os.WriteFile(filepath.Join(base, "observation-snapshot.json"), raw, 0600); writeErr != nil {
						t.Error("retain synthetic observation snapshot:", writeErr)
					}
				} else {
					t.Error("synthetic observation snapshot unavailable:", readErr)
				}
			}
			t.Logf("retain original supervised Bash evidence: %s %s; snapshot may be partial; no replay", base, scratch)
			return
		}
		for _, path := range []string{base, scratch} {
			if err := os.RemoveAll(path); err != nil {
				t.Error("remove exact disposable Bash tree:", err)
			}
		}
	})
	scratch, err = os.MkdirTemp("/private/tmp", "farol-supervised-bash-scratch-")
	must(t, err)
	identity := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		must(t, err)
		id := info.Sys().(*syscall.Stat_t)
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(id.Dev), 10),
			Inode:  strconv.FormatUint(id.Ino, 10),
		}
	}
	hash := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		must(t, err)
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	root, home := filepath.Join(base, "project"), filepath.Join(base, "home")
	for _, dir := range []string{root, home} {
		must(t, os.Mkdir(dir, 0700))
	}
	s, command := rootScopedFixture(t)
	s.RootVolumeOnly = true
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.MechanismSHA256 = hash(seatbeltExecutable)
	s.Executables = []ExecutablePin{{Path: "/bin/bash", SHA256: hash("/bin/bash")}}
	if cancelSleep {
		raw, err := os.ReadFile("../../../../../../../tooling/shell-platform.json")
		must(t, err)
		var declaration struct {
			Executables []ExecutablePin
		}
		must(t, json.Unmarshal(raw, &declaration))
		found := false
		for _, pin := range declaration.Executables {
			if pin.Path == "/bin/sleep" {
				// Any Mac may run this: TestNativeBrainLikeLauncher compares the declared digest.
				s.Executables = append(s.Executables, ExecutablePin{
					Path:   pin.Path,
					SHA256: hash(pin.Path),
				})
				found = true
			}
		}
		if !found {
			t.Fatal("sleep is not a declared executable")
		}
	}
	s.Snapshot.Participant.Grant.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
	command.Root, command.Cwd, command.RootIdentity = root, root, identity(root)
	command.Executable, command.ExecutableSHA256 = s.Executables[0].Path, s.Executables[0].SHA256
	// Builtins only, no command descendants or implicit HOME/toolchain grant.
	// Cross both the retained output page and private IPC chunk boundaries;
	// printf emits NUL/non-UTF-8 bytes directly, without Bash variable coercion.
	const script = `set -eu
[[ "$PWD" = "$1" && "$HOME" = "$2" && "$TMPDIR" = "$3" ]] || exit 91
printf 'root-scoped-bash\n'
for ((i=0; i<16385; i++)); do printf '\000\377A\n'; done
printf 'root-scoped-stderr\n\000\377ERR\n' >&2
exit 7
`
	const rootCode = 7
	command.Args = []string{"--noprofile", "--norc", "-c", script, "fixture", root, home, scratch}
	if cancelSleep {
		command.Args = []string{"--noprofile", "--norc", "-c", "set -eu\nsleep 0.01\nprintf 'pinned-sleep-ready\\n'\nexec sleep 10\n"}
	}
	command.Input, command.Write = nil, false
	command.Environment = seatbeltEnvironment(s, false)
	plan, err := compileSeatbelt(s, command)
	must(t, err)
	if len(plan.roots) != 1 || !hasParameterRule(plan, "allow file-read*", "subpath", root) ||
		hasParameterRule(plan, "allow file-read*", "subpath", home) ||
		hasParameterRule(plan, "allow file-read*", "subpath", base) ||
		hasParameterRule(plan, "allow file-write*", "subpath", root) || !strings.Contains(plan.source, "(deny network*)") {
		t.Fatal("synthetic compiler scope widened or lost network denial")
	}
	wantOut := append([]byte("root-scoped-bash\n"), bytes.Repeat([]byte{0, 255, 'A', '\n'}, 16385)...)
	wantErr := append([]byte("root-scoped-stderr\n"), []byte{0, 255, 'E', 'R', 'R', '\n'}...)
	if cancelSleep {
		wantOut, wantErr = []byte("pinned-sleep-ready\n"), nil
	}
	// All retained files are synthetic. Keep the exact profile and expected
	// bytes outside the command root if an assertion or native outcome is unknown.
	must(t, os.WriteFile(filepath.Join(base, "profile.sb"), []byte(plan.source), 0600))
	must(t, os.WriteFile(filepath.Join(base, "stdout.expected"), wantOut, 0600))
	must(t, os.WriteFile(filepath.Join(base, "stderr.expected"), wantErr, 0600))

	f = newWatchdogTransport(t, func(ctx context.Context, image, directory string, check func() error) (watchdogProcess, watchdogChannel, error) {
		return nativeWatchdogHost{}.Start(ctx, ExecutablePin{
			Path:   image,
			SHA256: hash(image),
		}, directory, check)
	})
	deadline, _ := f.ctx.Deadline()
	args := append(append(append([]string(nil), plan.arguments...), command.Executable), command.Args...)
	prepare := watchdogPrepare{
		Type:        "prepare",
		ID:          f.child.id,
		Executable:  seatbeltExecutable,
		Args:        args,
		Cwd:         root,
		Environment: map[string]string{},
		Stdin:       "",
		Deadline:    deadline.UnixMilli(),
	}
	for _, entry := range command.Environment {
		name, value, _ := strings.Cut(entry, "=")
		prepare.Environment[name] = value
	}
	rawPrepare, err := json.MarshalIndent(prepare, "", "  ")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(base, "prepare-snapshot.json"), rawPrepare, 0600))
	t.Logf("one confined supervised Bash attempt: tree=%s scratch=%s bashSHA256=%s mechanismSHA256=%s profileSHA256=%s helperPID=%d correlation=%s",
		base, scratch, command.ExecutableSHA256, s.MechanismSHA256, plan.digest, f.command.Process.Pid, f.child.id)
	if err := f.child.send(f.ctx, prepare); err != nil {
		t.Fatal("single confined prepare write", err)
	}
	if err := f.child.await(f.ctx, f.child.prepared); err != nil {
		t.Fatal("original confined prepared frame", err)
	}
	if err := f.child.send(f.ctx, watchdogControl{
		Type: "start",
		ID:   f.child.id,
	}); err != nil {
		t.Fatal("single confined release", err)
	}
	if err := f.child.await(f.ctx, f.child.ready); err != nil {
		t.Fatal("original confined ready frame", err)
	}
	if cancelSleep {
		for {
			out, err := f.observed.Read(f.ctx, process.Window{})
			if err != nil || out.Root != process.RootRunning || out.OutputDrained || out.CancelRequested {
				t.Fatal("original sleep readiness/root unavailable; no cancel", err)
			}
			if bytes.Equal(out.Stdout, wantOut) {
				break
			}
			select {
			case <-f.ctx.Done():
				t.Fatal("original sleep readiness deadline; no retry", f.ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
		receipt, err := f.observed.Cancel(f.ctx)
		if err != nil || receipt == nil || receipt.Status != process.CancelStatusRequested || receipt.Handle != f.observed.Handle() {
			t.Fatal("single original confined cancel ACK unavailable; no retry", err)
		}
	}
	observation := f.ended() // The one Wait, the drained decoder and the group's end.
	knownExit := observation.ExitCode != nil && *observation.ExitCode == rootCode && observation.ExitSignal == 0
	if cancelSleep {
		knownExit = observation.ExitCode == nil && observation.ExitSignal == int(syscall.SIGKILL)
	}
	if !knownExit || observation.CancelRequested != cancelSleep {
		t.Fatalf("known root exit unavailable: %+v", observation)
	}
	var actual []byte
	for offset := uint64(0); offset < uint64(len(wantOut)); {
		page, err := f.observed.Read(context.Background(), process.Window{StdoutOffset: offset})
		if err != nil || page.StdoutNext <= offset || page.StdoutNext > uint64(len(wantOut)) {
			t.Fatal("bounded retained output page unavailable", err)
		}
		actual = append(actual, page.Stdout...)
		offset = page.StdoutNext
	}
	if !bytes.Equal(actual, wantOut) || !bytes.Equal(observation.Stderr, wantErr) ||
		observation.StdoutBytes != uint64(len(wantOut)) || observation.StderrBytes != uint64(len(wantErr)) {
		t.Fatal("original drained binary/text output differs")
	}
	f.child.mutex.Lock()
	closed, uncertain := f.child.rootClosed, f.child.uncertain
	f.child.mutex.Unlock()
	if !closed || uncertain {
		t.Fatal("original root close unknown or promoted to cohort evidence")
	}
	accepted = true
	t.Log("known root code, drained binary/text output and original supervisor exit; original group gone, descendants unverified; no production qualification")
}

// Use the actual installed-runtime compiler with a disposable HOME and state.
// This proves neither packaged selection nor the owner's installed environment.
type developerSetup func(*SeatbeltSelection, string)

func developerCommand(t *testing.T, homeWorkspace bool, script string, setup ...developerSetup) watchdogPrepare {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	scratch, err := os.MkdirTemp("/private/tmp", "farol-tools-")
	must(t, err)
	t.Cleanup(func() { must(t, os.RemoveAll(scratch)) })
	home, tools := base+"/home", base+"/tools"
	root := home + "/project"
	if homeWorkspace {
		root = home
	}
	state := root + "/state"
	for _, dir := range []string{root, tools + "/excluded", state} {
		must(t, os.MkdirAll(dir, 0700))
	}
	for _, path := range []string{home + "/canary", tools + "/excluded/canary", state + "/canary", base + "/outside", tools + "/canary"} {
		must(t, os.WriteFile(path, []byte("private"), 0600))
	}
	must(t, os.WriteFile(tools+"/fixture", []byte("#!/bin/sh\necho external\n"), 0700))
	identity := func(dir string) authority.RootIdentity {
		id, err := LiveRootIdentity(dir)
		must(t, err)
		return id
	}
	pin := func(path string) ExecutablePin {
		b, err := os.ReadFile(path)
		must(t, err)
		return ExecutablePin{path, fmt.Sprintf("%x", sha256.Sum256(b))}
	}
	s, c := rootScopedFixture(t)
	s.HostRuntime, err = DiscoverInstalledHostRuntime(t.Context())
	must(t, err)
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.RootVolumeOnly = true
	s.ProtectedState = &ProtectedBundle{
		Path:     state,
		Identity: identity(state),
	}
	s.Login = Login{
		User:  "fixture",
		Shell: "/bin/bash",
		Path:  tools + ":" + os.Getenv("PATH"),
	}
	s.Executables = []ExecutablePin{pin("/bin/bash"), pin("/bin/sh")}
	s.MechanismSHA256 = pin(seatbeltExecutable).SHA256
	s.Snapshot.Participant.Grant.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
	s.Snapshot.Approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "other", Path: tools + "/excluded"}}
	c.Root, c.Cwd, c.RootIdentity = root, root, identity(root)
	c.Executable, c.ExecutableSHA256 = s.Executables[0].Path, s.Executables[0].SHA256
	c.Args = []string{"--noprofile", "--norc", "-c", "set -euo pipefail\n" + script, "fixture", base, tools}
	for _, configure := range setup {
		configure(&s, root)
	}
	c.Input, c.Write, c.Environment = nil, true, seatbeltEnvironment(s, true)
	plan, err := compileSeatbelt(s, c)
	must(t, err)
	args := append(plan.arguments, c.Executable)
	order := anchorPrepare(root, time.Minute, nil, seatbeltExecutable, append(args, c.Args...)...)
	for _, variable := range c.Environment {
		k, v, _ := strings.Cut(variable, "=")
		order.Environment[k] = v
	}
	return order
}

func runDeveloper(t *testing.T, homeWorkspace bool, script string, setup ...developerSetup) {
	t.Helper()
	order := developerCommand(t, homeWorkspace, script+"\nprintf 'complete\\n'\n", setup...)
	cmd := exec.Command(order.Executable, order.Args...)
	cmd.Dir = order.Cwd
	for k, v := range order.Environment {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil || !strings.HasSuffix(string(output), "complete\n") {
		t.Fatalf("confined tools: %v\n%s%s", err, output, stderr.String())
	}
	// Xcode can fall back to NSCachesDirectory and run without FSEvents.
	for _, line := range strings.Split(stderr.String(), "\n") {
		if line != "" && !(strings.Contains(line, "xcodebuild[") && (strings.Contains(line, "DVTFilePathFSEvents: Failed to start fs event stream") || strings.Contains(line, "Using NSCachesDirectory instead."))) {
			t.Errorf("unexpected diagnostic: %s", line)
		}
	}
	t.Logf("%s", output)
}

func TestNativeWorkspaceTools(t *testing.T) {
	script := `
[ "$(fixture)" = external ]
mkdir src
printf 'b:2\na:1\n' > src/data
find src -type f | xargs grep -h ':' | sed 's/:/ /' | awk '{print $1}' | sort | head -2 | tail -1 | cut -c1 | tr b B > result
[ "$(cat result)" = B ]
[ "$(wc -l < src/data)" -eq 2 ]
printf 'all:\n\t@echo made\n' > Makefile
make > built
[ "$(cat built)" = made ]
curl --version
python3 -c 'import json; print(json.dumps(42))'
node -e 'console.log(process.version); require("os").userInfo()'
id -un > account
[ -s account ]
npm --version
`
	if _, err := exec.LookPath("rg"); err == nil {
		script += "rg -q 'a:1' src/data\n"
	}
	runDeveloper(t, true, script)
}

// Populate a real module cache entirely from a disposable file proxy.
func offlineModule(t *testing.T, root, cache string) {
	t.Helper()
	proxy := t.TempDir()
	version := proxy + "/example.invalid/dep/@v/v1.0.0"
	must(t, os.MkdirAll(filepath.Dir(version), 0700))
	mod := []byte("module example.invalid/dep\n\ngo 1.22\n")
	must(t, os.WriteFile(version+".mod", mod, 0600))
	must(t, os.WriteFile(version+".info", []byte(`{"Version":"v1.0.0","Time":"2026-01-01T00:00:00Z"}`), 0600))
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for name, data := range map[string][]byte{
		"go.mod": mod,
		"dep.go": []byte("package dep\nconst Value = 42\n"),
	} {
		f, err := w.Create("example.invalid/dep@v1.0.0/" + name)
		must(t, err)
		_, err = f.Write(data)
		must(t, err)
	}
	must(t, w.Close())
	must(t, os.WriteFile(version+".zip", archive.Bytes(), 0600))
	must(t, os.WriteFile(root+"/go.mod", []byte("module example.invalid/fixture\n\ngo 1.22\nrequire example.invalid/dep v1.0.0\n"), 0600))
	must(t, os.WriteFile(root+"/main.go", []byte("package main\nimport \"example.invalid/dep\"\nfunc main(){ if dep.Value != 42 { panic(0) } }\n"), 0600))
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin/go"), "mod", "download", "example.invalid/dep")
	cmd.Dir, cmd.Env = root, []string{"HOME=" + root, "GOPROXY=file://" + proxy, "GOSUMDB=off", "GOTOOLCHAIN=local", "GOMODCACHE=" + cache}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("populate: %v: %s", err, out)
	}
	t.Cleanup(func() { must(t, os.Chmod(cache+"/example.invalid/dep@v1.0.0", 0700)) })
}

func TestNativeWorkspaceGo(t *testing.T) {
	runDeveloper(t, false, `
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
[ "$GOMODCACHE" = "$HOME/modules" ]
if touch "$GOMODCACHE/write" 2>/dev/null; then exit 1; fi
go version
printf 'package main\nimport "testing"\nfunc TestOK(t *testing.T) {}\n' > main_test.go
go build -p=2 -mod=readonly -o hello .
./hello
go test -p=2 -mod=readonly -count=1 .
`, func(s *SeatbeltSelection, root string) {
		s.Login.Path = filepath.Join(runtime.GOROOT(), "bin") + ":/usr/bin:/bin"
		cache := s.Home + "/modules"
		offlineModule(t, root, cache)
		s.Login.GoModCache = cache
		addRootScope(s, "modules", cache, authority.ReadAccess)
		id, err := LiveRootIdentity(cache)
		must(t, err)
		s.Snapshot.Approval.Workspaces[1].RootIdentity = id
	})
}

func TestNativeWorkspaceGitInstallations(t *testing.T) {
	for _, name := range []string{"measured", "homebrew"} {
		t.Run(name, func(t *testing.T) {
			runDeveloper(t, true, `
gitbin=${PATH%%:*}
[ "$(command -v git)" = "$gitbin/git" ]
[ -z "${GIT_EXEC_PATH+x}${GIT_TEMPLATE_DIR+x}" ]
[ "$(git --exec-path)" -ef "$PWD/expected-helpers" ]
git init -q
cat > .git/hooks/pre-commit <<'HOOK'
#!/bin/sh
set -e
test "$(command -v git)" -ef "$PWD/expected-git"
test "$(git --exec-path)" -ef "$PWD/expected-helpers"
echo done > hook-output
HOOK
chmod +x .git/hooks/pre-commit
git -c user.name=Fixture -c user.email=fixture@example.invalid commit --allow-empty -qm initial
[ "$(cat hook-output)" = done ]
`, func(s *SeatbeltSelection, root string) {
				bin := s.HostRuntime.GitBin()
				if bin == "" {
					t.Fatal("measured Git required")
				}
				s.Login.Path = bin + ":/usr/bin:/bin"
				if name == "homebrew" {
					bin = "/opt/homebrew/bin"
					if _, err := os.Stat(bin + "/git"); os.IsNotExist(err) {
						t.Skip("Homebrew Git absent")
					}
					s.Login.Path = bin + ":" + s.Login.Path
				}
				image, err := filepath.EvalSymlinks(bin + "/git")
				must(t, err)
				must(t, os.Symlink(image, root+"/expected-git"))
				must(t, os.Symlink(filepath.Dir(filepath.Dir(image))+"/libexec/git-core", root+"/expected-helpers"))
			})
		})
	}
}

func TestNativeWorkspaceGitHook(t *testing.T) {
	runDeveloper(t, true, `
git init -q
printf '#!/bin/sh\npython3 -c "print(42)" > hook-output\n' > .git/hooks/pre-commit
chmod +x .git/hooks/pre-commit
printf content > tracked
git add tracked
git -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm initial
[ "$(cat hook-output)" = 42 ]
[ "$(git show HEAD:tracked)" = content ]
`)
}

func TestNativeWorkspaceRefusals(t *testing.T) {
	runDeveloper(t, false, `
[ "$(fixture)" = external ]
if shopt -q login_shell; then exit 1; fi
[ -z "${BASH_ENV+x}${ENV+x}" ]
python3 - "$1" "$2" <<'PY'
import errno, os, socket, sys
base, tools = sys.argv[1:]
def refused(action):
    try:
        action()
    except OSError as e:
        if e.errno in (errno.EPERM, errno.EACCES):
            return
        raise
    raise RuntimeError("expected a refusal")
for path in [base+"/outside", tools+"/canary", "state/canary"]:
    refused(lambda: open(path, "w"))
closed = [tools+"/excluded/canary", os.path.realpath("state")+"/canary"]
for path in [os.environ["HOME"]+"/canary", "state/canary"] + closed:
    refused(lambda: open(path).read())
# The same file under another case, the firmlink spelling and a link.
for n, path in enumerate(closed):
    folder, name = os.path.split(path)
    refused(lambda: open(os.path.dirname(folder)+"/"+os.path.basename(folder).upper()+"/"+name).read())
    refused(lambda: open("/System/Volumes/Data"+path).read())
    os.symlink(path, "link%d" % n)
    refused(lambda: open("link%d" % n).read())
for address in ["127.0.0.1", "192.0.2.1"]:
    with socket.socket() as sock:
        sock.settimeout(1)
        refused(lambda: sock.connect((address, 80)))
PY
`)
}

func TestNativeWorkspaceDeadline(t *testing.T) {
	order := developerCommand(t, false, "(printf 'ready\\n'; exec sleep 60) & wait")
	f := newWatchdogTransport(t, startWatchdog)
	until := time.Now().Add(2 * time.Second)
	order.Deadline = until.UnixMilli()
	f.run(order)
	f.printed("ready\n")
	f.settle()
	out := f.read(process.Window{})
	living, err := livingMembers(f.group())
	if err != nil || living != 0 || time.Now().Before(until.Truncate(time.Millisecond)) || time.Since(until) > 5*time.Second ||
		out.CancelRequested || out.DescendantCleanup != process.CleanupUnverified {
		t.Fatalf("deadline: living=%d err=%v observation=%+v", living, err, out)
	}
	t.Logf("watchdog deadline, no living original group member, root=%s group=%s descendants=%s", out.Root, out.GroupCleanup, out.DescendantCleanup)
}
