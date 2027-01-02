//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	"github.com/legrch/farol/tests/support/proxyfixture"
)

// daemonFixture is a stand-in Codex whose daemon commands run what a test
// wrote, and the home it keeps its server in. No Codex is involved.
type daemonFixture struct {
	t          *testing.T
	root       string
	home       string
	host       clientport.CodexHost
	daemon     *Daemon
	inspection codex.Inspection
	inspected  int
	// signed, where it is set, is the only file that has OpenAI's signature.
	signed string
	// during runs while the signature is asked, between the two looks at a file.
	during func()
}

func (f *daemonFixture) Inspect(_ context.Context, path string) codex.Inspection {
	f.inspected++
	if f.during != nil {
		f.during()
	}
	if f.signed != "" && path != f.signed {
		return codex.Inspection{Verified: true}
	}
	return f.inspection
}

func standDaemon(t *testing.T) *daemonFixture {
	t.Helper()
	root, err := os.MkdirTemp(proxyfixture.TemporaryRoot, "farol-d-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	f := &daemonFixture{
		t:    t,
		root: root,
		home: filepath.Join(root, "h"),
		inspection: codex.Inspection{
			Verified: true,
			Trusted:  true,
		},
	}
	f.daemon = NewDaemon(root, filepath.Join(root, "scratch"), f)
	t.Cleanup(func() { f.closed() })
	script := "#!/bin/sh\n" + `[ "$1 $2" = "app-server daemon" ] || exit 64` + "\n" + `echo "$3" >> "$0.asked"; env > "$0.environment"; . "$0.$3"` + "\n"
	f.write(filepath.Join(root, "codex"), script)
	sum := sha256.Sum256([]byte(script))
	f.host = clientport.CodexHost{
		Executable: filepath.Join(root, "codex"),
		SHA256:     hex.EncodeToString(sum[:]),
		Home:       f.home,
	}
	f.write(filepath.Join(f.release(), "bin/codex"), "managed")
	if err := os.Symlink(f.release(), filepath.Join(codex.DaemonPackage(f.home), "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(codex.ControlSocket(f.home)), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", codex.ControlSocket(f.home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(codex.ControlSocket(f.home), 0o700); err != nil {
		t.Fatal(err)
	}
	f.does("version", f.after(`echo '{"status":"notRunning"}'`))
	f.does("start", f.says("started"))
	return f
}

// after is a version command of a server that runs once a start was asked, and
// does what is given before that.
func (f *daemonFixture) after(before string) string {
	return `if grep -qx start "$0.asked"; then ` + f.says("running") + `; else ` + before + `; fi`
}

func (f *daemonFixture) release() string { return codex.DaemonPackage(f.home) + "/releases/one" }

func (f *daemonFixture) write(path, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte(text), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		f.t.Fatal(err)
	}
}

// closed ends the daemon and waits for all it began.
func (f *daemonFixture) closed() {
	f.t.Helper()
	if err := f.daemon.Close(context.Background()); err != nil {
		f.t.Error(err)
	}
}

func (f *daemonFixture) does(verb, script string) { f.write(f.host.Executable+"."+verb, script+"\n") }

func (f *daemonFixture) answer(status string) string {
	return fmt.Sprintf(`{"status":"%s","backend":"pid","pid":7,"managedCodexPath":"%s/current/bin/codex","managedCodexVersion":"1","socketPath":"%s","appServerVersion":"1"}`,
		status, codex.DaemonPackage(f.home), codex.ControlSocket(f.home))
}

func (f *daemonFixture) says(status string) string { return "echo '" + f.answer(status) + "'" }

func (f *daemonFixture) asked() string {
	raw, _ := os.ReadFile(f.host.Executable + ".asked")
	return strings.Join(strings.Fields(string(raw)), " ")
}

func (f *daemonFixture) ensure() (codex.Server, error) {
	return f.daemon.Ensure(context.Background(), f.host)
}

func (f *daemonFixture) refused(code string) {
	f.t.Helper()
	if server, err := f.ensure(); refusal(err).Code != code || server != (codex.Server{}) {
		f.t.Error("want ", code, " answered ", server, err)
	}
}

// reaches waits until a command has been asked this often.
func (f *daemonFixture) reaches(asked string) {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); f.asked() != asked; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatal("asked ", f.asked())
		}
	}
}

func TestEnsureRunsTheCommandWithExactlyItsEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture")
	f := standDaemon(t)
	f.does("start", `pwd > "$0.folder"; [ -z "$(cat)" ] || exit 3`+"\n"+f.says("started"))
	if _, err := f.ensure(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(f.host.Executable + ".environment")
	// The shell of the stand-in adds these of its own.
	got := slices.DeleteFunc(strings.Fields(string(raw)), func(line string) bool {
		name, _, _ := strings.Cut(line, "=")
		return name == "PWD" || name == "SHLVL" || name == "_" || name == "OLDPWD"
	})
	slices.Sort(got)
	want := []string{"CODEX_HOME=" + f.home, "HOME=" + f.root, "NO_COLOR=1", "PATH=" + boundaryclient.ChildPath, "TERM=dumb"}
	if !slices.Equal(got, want) {
		t.Error(got)
	}
	if folder, _ := os.ReadFile(f.host.Executable + ".folder"); string(folder) != f.daemon.scratch+"\n" {
		t.Errorf("ran in %q", folder)
	}
}

func TestEnsureIsNotHeldByWhatKeepsThePipesAndCloseLeavesTheServer(t *testing.T) {
	f := standDaemon(t)
	f.daemon.bounds.drain = 100 * time.Millisecond
	f.does("start", `sleep 20 & echo $! > "$0.server"`+"\n"+f.says("started"))
	t.Cleanup(func() {
		raw, _ := os.ReadFile(f.host.Executable + ".server")
		if server, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			_ = syscall.Kill(server, syscall.SIGKILL)
		}
	})
	began := time.Now()
	if _, err := f.ensure(); err != nil || time.Since(began) > 10*time.Second {
		t.Fatal(err, time.Since(began))
	}
	f.closed()
	raw, _ := os.ReadFile(f.host.Executable + ".server")
	server, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || syscall.Kill(server, 0) != nil {
		t.Error("the server is gone: ", err)
	}
	f.refused(codex.DaemonUnavailable)
}

func TestCloseEndsTheCommandThatRuns(t *testing.T) {
	f := standDaemon(t)
	f.does("start", "exec sleep 20")
	out := make(chan error, 1)
	go func() { _, err := f.ensure(); out <- err }()
	f.reaches("version start")
	began := time.Now()
	f.closed()
	if err := <-out; refusal(err).Code != codex.DaemonStartUnknown || time.Since(began) > 10*time.Second {
		t.Error(err, time.Since(began))
	}
}

// A command whose pipes are still held is not joined at once: what it did is not
// known until a later Close sees its end.
func TestCloseSaysUnknownOfACommandItCannotJoinInTime(t *testing.T) {
	f := standDaemon(t)
	f.daemon.bounds.drain = 2 * time.Second
	f.does("start", `sleep 20 & echo $! > "$0.server"`+"\n"+`exec sleep 20`)
	t.Cleanup(func() {
		raw, _ := os.ReadFile(f.host.Executable + ".server")
		if server, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			_ = syscall.Kill(server, syscall.SIGKILL)
		}
	})
	out := make(chan error, 1)
	go func() { _, err := f.ensure(); out <- err }()
	f.reaches("version start")
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if raw, _ := os.ReadFile(f.host.Executable + ".server"); len(raw) != 0 {
			break
		} else if time.Now().After(end) {
			t.Fatal("the command did not leave its child")
		}
	}
	bounded, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	began := time.Now()
	if err := f.daemon.Close(bounded); err != domain.ErrUnknown || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
	f.closed()
	if err := <-out; refusal(err).Code != codex.DaemonStartUnknown {
		t.Fatal(err)
	}
}

// app turns the release into one of the Codex inside ChatGPT.app, with the entry
// script as that app has it, and answers the program that the script runs.
func (f *daemonFixture) app() string {
	f.t.Helper()
	script, err := os.ReadFile("testdata/entry.sh")
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(f.release()+"/bin/codex", string(script))
	f.signed = f.release() + "/CodexCLI.app/Contents/MacOS/codex"
	f.write(f.signed, "signed program")
	return f.signed
}

// The command that replaces the executable is answered to nobody, and the file
// that took its name gets no command.
func TestEnsureGivesNoCommandToAReplacedExecutable(t *testing.T) {
	const replace = `printf '#!/bin/sh\necho "$3" >> "$0.replacement"\n' > "$0.new"; chmod 700 "$0.new"; mv "$0.new" "$0"`
	for name, tc := range map[string]struct {
		version string
		start   string
		code    string
		asked   string
	}{
		"during version":          {replace + "; exit 1", "", codex.DaemonIdentityMismatch, "version"},
		"during a stopped answer": {replace + `; echo '{"status":"stopped"}'`, "", codex.DaemonIdentityMismatch, "version"},
		"during start":            {`echo '{"status":"stopped"}'`, replace, codex.DaemonStartUnknown, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", tc.version)
			f.does("start", tc.start+"\n"+f.says("started"))
			f.refused(tc.code)
			if given, err := os.ReadFile(f.host.Executable + ".replacement"); err == nil || f.asked() != tc.asked {
				t.Errorf("the replacement was asked %q, the proven one %q", given, f.asked())
			}
		})
	}
}

// A name that no longer has the proven file is not started at all.
func TestADaemonCommandIsNotStartedUnderAReplacedName(t *testing.T) {
	f := standDaemon(t)
	proven, err := executable(context.Background(), f.host)
	if err != nil {
		t.Fatal(err)
	}
	if err := private(f.daemon.scratch); err != nil {
		t.Fatal(err)
	}
	f.write(f.host.Executable+".new", "#!/bin/sh\n"+`echo "$3" >> "$0.replacement"`+"\n")
	if err := os.Rename(f.host.Executable+".new", f.host.Executable); err != nil {
		t.Fatal(err)
	}
	if _, err := f.daemon.command(context.Background(), f.host, proven, "version", time.Second); !errors.Is(err, errRenamed) {
		t.Error(err)
	}
	if given, err := os.ReadFile(f.host.Executable + ".replacement"); err == nil {
		t.Errorf("the replacement was asked %q", given)
	}
}

// waits is a command that waits until the test lets it go.
const waits = `while [ ! -e "$0.go" ]; do sleep 0.01; done; `

type answered struct {
	server codex.Server
	found  bool
	err    error
}

// joiner closes joined once the daemon first waits on the caller's context,
// which it does only after it has joined or begun a flight.
type joiner struct {
	context.Context
	once   *sync.Once
	joined chan struct{}
}

func (j joiner) Done() <-chan struct{} {
	j.once.Do(func() { close(j.joined) })
	return j.Context.Done()
}

// join asks in the background and returns once the caller waits.
func (f *daemonFixture) join(ctx context.Context, starts bool) <-chan answered {
	f.t.Helper()
	caller := joiner{ctx, &sync.Once{}, make(chan struct{})}
	out := make(chan answered, 1)
	go func() {
		if starts {
			server, err := f.daemon.Ensure(caller, f.host)
			out <- answered{server, err == nil, err}
			return
		}
		server, err := f.daemon.Find(caller, f.host)
		found := server != nil
		var value codex.Server
		if found {
			value = *server
		}
		out <- answered{
			server: value,
			found:  found,
			err:    err,
		}
	}()
	select {
	case <-caller.joined:
	case <-time.After(5 * time.Second):
		f.t.Fatal("did not wait")
	}
	return out
}

func (f *daemonFixture) let() { f.write(f.host.Executable+".go", "") }

func TestCloseEndsAFind(t *testing.T) {
	f := standDaemon(t)
	f.does("version", "exec sleep 20")
	find := f.join(context.Background(), false)
	f.reaches("version")
	began := time.Now()
	f.closed()
	// A cut look is the refusal that it is for an Ensure.
	if got := <-find; got.found || refusal(got.err).Code != codex.DaemonStartUnknown || time.Since(began) > 10*time.Second {
		t.Error(got, time.Since(began))
	}
	if server, err := f.daemon.Find(context.Background(), f.host); server != nil || refusal(err).Code != codex.DaemonUnavailable || f.asked() != "version" {
		t.Error(server, err, f.asked())
	}
}

// codexLink is the shape Codex's daemon leaves: at the socket's path a link into
// its folder of the shared temporary one, and the socket there.
type codexLink struct {
	link      string
	temporary string
	folder    string
	target    string
}

// shortFolder stands for the shared temporary folder. A socket path below it has
// the daemon folder and a digest to hold, so its own name must be very short.
func shortFolder(t *testing.T) string {
	t.Helper()
	for {
		folder := fmt.Sprintf("%s/f%05x", proxyfixture.TemporaryRoot, rand.IntN(1<<20))
		err := os.Mkdir(folder, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(folder) })
		return folder
	}
}

// linked moves the socket that listens at path to where Codex would keep it.
func linked(t *testing.T, path string) codexLink {
	t.Helper()
	l := codexLink{
		link:      path,
		temporary: shortFolder(t),
	}
	l.folder = l.temporary + "/codex-daemon-" + strconv.Itoa(os.Getuid())
	sum := sha256.Sum256([]byte(path))
	l.target = l.folder + "/" + hex.EncodeToString(sum[:])
	if err := errors.Join(os.Mkdir(l.folder, 0o700), os.Rename(path, l.target), os.Symlink(l.target, path)); err != nil {
		t.Fatal(err)
	}
	return l
}

func listenAt(t *testing.T, path string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{
		Name: path,
		Net:  "unix",
	})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func relink(t *testing.T, path, target string) {
	t.Helper()
	if err := errors.Join(os.Remove(path), os.Symlink(target, path)); err != nil {
		t.Fatal(err)
	}
}

// codexLinkCases are the links a host may keep: want is nil where the socket is
// admitted. The boundary proves what it reads twice.
var codexLinkCases = map[string]struct {
	change func(*testing.T, codexLink)
	want   error
}{
	"Codex's link": {change: func(*testing.T, codexLink) {}},
	"another digest": {func(t *testing.T, l codexLink) {
		other := l.folder + "/" + strings.Repeat("0", 64)
		listenAt(t, other)
		relink(t, l.link, other)
	}, boundaryclient.ErrAlias},
	"the folder of another user": {func(t *testing.T, l codexLink) {
		folder := l.temporary + "/codex-daemon-" + strconv.Itoa(os.Getuid()+1)
		target := filepath.Join(folder, filepath.Base(l.target))
		if err := errors.Join(os.Mkdir(folder, 0o700), os.Rename(l.target, target)); err != nil {
			t.Fatal(err)
		}
		relink(t, l.link, target)
	}, boundaryclient.ErrAlias},
	"a folder others may enter": {func(t *testing.T, l codexLink) {
		if err := os.Chmod(l.folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a folder that is a link": {func(t *testing.T, l codexLink) {
		moved := l.temporary + "/m"
		if err := errors.Join(os.Rename(l.folder, moved), os.Symlink(moved, l.folder)); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a parent others may write": {func(t *testing.T, l codexLink) {
		if err := os.Chmod(filepath.Dir(l.link), 0o722); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a file for a target": {func(t *testing.T, l codexLink) {
		if err := errors.Join(os.Remove(l.target), os.WriteFile(l.target, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a link for a target": {func(t *testing.T, l codexLink) {
		other := l.temporary + "/s"
		if err := os.Rename(l.target, other); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, l.target); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a target others may write": {func(t *testing.T, l codexLink) {
		if err := os.Chmod(l.target, 0o722); err != nil {
			t.Fatal(err)
		}
	}, boundaryclient.ErrSocket},
	"a link into another place": {func(t *testing.T, l codexLink) {
		other := l.temporary + "/s"
		listenAt(t, other)
		relink(t, l.link, other)
	}, boundaryclient.ErrAlias},
	"a relative link": {func(t *testing.T, l codexLink) {
		relative, err := filepath.Rel(filepath.Dir(l.link), l.target)
		if err != nil {
			t.Fatal(err)
		}
		relink(t, l.link, relative)
	}, boundaryclient.ErrAlias},
	"a dangling link": {func(t *testing.T, l codexLink) {
		if err := os.Remove(l.target); err != nil {
			t.Fatal(err)
		}
	}, fs.ErrNotExist},
}

func socketNode(t *testing.T, path string) boundaryclient.ControlSocket {
	t.Helper()
	var native syscall.Stat_t
	if err := syscall.Lstat(path, &native); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return boundaryclient.ControlSocket{
		Path:   path,
		Device: uint64(native.Dev),
		Inode:  native.Ino,
		Made:   info.ModTime().UnixNano(),
	}
}
