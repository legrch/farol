//go:build darwin || linux

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// daemonFixture is a stand-in Codex whose daemon commands run what a test
// wrote, and the home it keeps its server in. No Codex is involved.
type daemonFixture struct {
	t          *testing.T
	root, home string
	host       client.CodexHost
	daemon     *Daemon
	inspection domain.Inspection
	inspected  int
	// signed, where it is set, is the only file that has OpenAI's signature.
	signed string
	// during runs while the signature is asked, between the two looks at a file.
	during func()
}

func (f *daemonFixture) Inspect(_ context.Context, path string) domain.Inspection {
	f.inspected++
	if f.during != nil {
		f.during()
	}
	if f.signed != "" && path != f.signed {
		return domain.Inspection{Verified: true}
	}
	return f.inspection
}

func standDaemon(t *testing.T) *daemonFixture {
	t.Helper()
	root, err := os.MkdirTemp(temporaryRoot, "farol-d-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	f := &daemonFixture{t: t, root: root, home: filepath.Join(root, "h"), inspection: domain.Inspection{Verified: true, Trusted: true}}
	f.daemon = NewDaemon(root, filepath.Join(root, "scratch"), f)
	t.Cleanup(func() { f.closed() })
	script := "#!/bin/sh\n" + `[ "$1 $2" = "app-server daemon" ] || exit 64` + "\n" + `echo "$3" >> "$0.asked"; env > "$0.environment"; . "$0.$3"` + "\n"
	f.write(filepath.Join(root, "codex"), script)
	sum := sha256.Sum256([]byte(script))
	f.host = client.CodexHost{Executable: filepath.Join(root, "codex"), SHA256: hex.EncodeToString(sum[:]), Home: f.home}
	f.write(filepath.Join(f.release(), "bin/codex"), "managed")
	if err := os.Symlink(f.release(), filepath.Join(domain.DaemonPackage(f.home), "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(domain.ControlSocket(f.home)), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", domain.ControlSocket(f.home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(domain.ControlSocket(f.home), 0o700); err != nil {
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

func (f *daemonFixture) release() string { return domain.DaemonPackage(f.home) + "/releases/one" }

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
		status, domain.DaemonPackage(f.home), domain.ControlSocket(f.home))
}

func (f *daemonFixture) says(status string) string { return "echo '" + f.answer(status) + "'" }

func (f *daemonFixture) asked() string {
	raw, _ := os.ReadFile(f.host.Executable + ".asked")
	return strings.Join(strings.Fields(string(raw)), " ")
}

func (f *daemonFixture) ensure() (domain.Server, error) {
	return f.daemon.Ensure(context.Background(), f.host)
}

func (f *daemonFixture) refused(code string) {
	f.t.Helper()
	if server, err := f.ensure(); refusal(err).Code != code || server != (domain.Server{}) {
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

func TestEnsureStartsOnlyWhatDoesNotRunAndProvesIt(t *testing.T) {
	for name, tc := range map[string]struct{ version, start, asked string }{
		"not running by its status": {`echo '{"status":"stopped"}'`, "alreadyRunning", "version start version"},
		"running":                   {"running", "", "version"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			if tc.version == "running" {
				tc.version = f.says("running")
			} else {
				tc.version = f.after(tc.version)
			}
			f.does("version", tc.version)
			f.does("start", f.says(tc.start))
			server, err := f.ensure()
			var socket syscall.Stat_t
			if err := syscall.Lstat(domain.ControlSocket(f.home), &socket); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte("managed"))
			want := domain.Server{Socket: domain.ControlSocket(f.home), ManagedPath: f.release() + "/bin/codex", ManagedDigest: hex.EncodeToString(sum[:]),
				Version: "1", ServerIdentity: domain.ServerIdentity{Device: uint64(socket.Dev), Inode: uint64(socket.Ino), Made: socketNode(t, domain.ControlSocket(f.home)).made}}
			if err != nil || server != want || f.asked() != tc.asked {
				t.Error(server, err, f.asked())
			}
		})
	}
}

func TestEnsureReadsTheObjectAmongLogLinesOfBothStreams(t *testing.T) {
	for name, stream := range map[string]string{"output": "", "errors": " >&2"} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			other := map[string]string{"": " >&2", " >&2": ""}[stream]
			f.does("start", "echo 'Installing daemon from CLI version 1'"+other+"\necho '{\"stage\":\"a\",\"event\":\"b\"}'"+other+"\n"+f.says("started")+stream)
			if _, err := f.ensure(); err != nil {
				t.Error(err)
			}
		})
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
	want := []string{"CODEX_HOME=" + f.home, "HOME=" + f.root, "NO_COLOR=1", "PATH=" + childPath, "TERM=dumb"}
	if !slices.Equal(got, want) {
		t.Error(got)
	}
	if folder, _ := os.ReadFile(f.host.Executable + ".folder"); string(folder) != f.daemon.scratch+"\n" {
		t.Errorf("ran in %q", folder)
	}
}

func TestEnsureRefusesAnotherServer(t *testing.T) {
	// Codex says that the server runs, unless the case says otherwise.
	for name, given := range map[string]func(*daemonFixture){
		"another socket": func(f *daemonFixture) {
			f.does("version", strings.Replace(f.says("running"), "app-server-control.sock", "other.sock", 1))
		},
		"another home": func(f *daemonFixture) {
			f.does("version", strings.ReplaceAll(f.says("running"), f.home, f.root+"/other"))
		},
		"a managed path outside": func(f *daemonFixture) {
			f.does("version", strings.Replace(f.says("running"), domain.DaemonPackage(f.home)+"/current", f.root, 1))
		},
		"a link that leads outside": func(f *daemonFixture) {
			current := domain.DaemonPackage(f.home) + "/current"
			f.write(f.root+"/out/bin/codex", "managed")
			if err := os.Remove(current); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(f.root+"/out", current); err != nil {
				f.t.Fatal(err)
			}
		},
		"a file others may write": func(f *daemonFixture) {
			if err := os.Chmod(f.release()+"/bin/codex", 0o722); err != nil {
				f.t.Fatal(err)
			}
		},
		"no signature of OpenAI": func(f *daemonFixture) { f.inspection = domain.Inspection{Verified: true, Team: "another"} },
		"no socket": func(f *daemonFixture) {
			if err := os.Remove(domain.ControlSocket(f.home)); err != nil {
				f.t.Fatal(err)
			}
		},
		"a file for a socket": func(f *daemonFixture) {
			if err := os.Remove(domain.ControlSocket(f.home)); err != nil {
				f.t.Fatal(err)
			}
			f.write(domain.ControlSocket(f.home), "")
		},
		"another executable": func(f *daemonFixture) { f.host.SHA256 = strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", f.says("running"))
			given(f)
			f.refused(domain.DaemonIdentityMismatch)
		})
	}
}

func TestEnsureMeasuresTheManagedFileThatIsThere(t *testing.T) {
	f := standDaemon(t)
	managed := f.release() + "/bin/codex"
	// Only a file that has settled keeps its digest.
	time.Sleep(settled + 100*time.Millisecond)
	first, err := f.ensure()
	if err != nil || f.daemon.digest.value != first.ManagedDigest {
		t.Fatal(first, err)
	}
	f.write(managed, "another")
	second, err := f.ensure()
	sum := sha256.Sum256([]byte("another"))
	if err != nil || second.ManagedDigest != hex.EncodeToString(sum[:]) {
		t.Error(second, err)
	}
}

func TestEnsureAsksForTheSignatureOfAnUnchangedFileOnce(t *testing.T) {
	f := standDaemon(t)
	// Only a file that has settled keeps what was proven of it.
	time.Sleep(settled + 100*time.Millisecond)
	for range 2 {
		if _, err := f.ensure(); err != nil {
			t.Fatal(err)
		}
	}
	if f.inspected != 1 {
		t.Fatal("asked of an unchanged file ", f.inspected)
	}
	f.write(f.release()+"/bin/codex", "another")
	f.inspection = domain.Inspection{Verified: true, Team: "another"}
	f.refused(domain.DaemonIdentityMismatch)
	f.refused(domain.DaemonIdentityMismatch)
	if f.inspected != 3 {
		t.Error("asked after a change ", f.inspected)
	}
}

func TestEnsureRefusesWhatItCannotRead(t *testing.T) {
	const stopped = `echo '{"status":"stopped"}'`
	for name, tc := range map[string]struct{ version, start, code, asked string }{
		"a version that says nothing": {"echo hello", "", domain.DaemonStartUnknown, "version"},
		"a start that says nothing":   {stopped, "echo '{}'", domain.DaemonStartUnknown, "version start"},
		"a start that says too much":  {stopped, "head -c 70000 /dev/zero", domain.DaemonStartUnknown, "version start"},
		"a start that fails":          {stopped, "exit 2", domain.DaemonUnavailable, "version start"},
		"a start that starts nothing": {stopped, `echo '{"status":"stopped"}'`, domain.DaemonUnavailable, "version start"},
		"an unfamiliar start":         {stopped, `echo '{"status":"starting"}'`, domain.DaemonStartUnknown, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", tc.version)
			f.does("start", tc.start)
			f.refused(tc.code)
			if f.asked() != tc.asked {
				t.Error(f.asked())
			}
		})
	}
}

func TestEnsureAsksAfterACutStartBeforeItStartsAgain(t *testing.T) {
	f := standDaemon(t)
	f.daemon.bounds.start = 300 * time.Millisecond
	f.does("version", `echo '{"status":"stopped"}'`)
	f.does("start", "exec sleep 10")
	f.refused(domain.DaemonStartUnknown)
	f.does("version", "echo starting")
	f.refused(domain.DaemonStartUnknown)
	f.does("version", f.says("running"))
	if _, err := f.ensure(); err != nil || f.asked() != "version start version version" {
		t.Error(err, f.asked())
	}
}

func TestEnsureRunsOneFlightAndALeavingCallerEndsOnlyItsWaiting(t *testing.T) {
	f := standDaemon(t)
	f.does("start", `while [ ! -e "$0.go" ]; do sleep 0.01; done`+"\n"+f.says("started"))
	type answer struct {
		server domain.Server
		err    error
	}
	ask := func(ctx context.Context, host client.CodexHost) <-chan answer {
		out := make(chan answer, 1)
		go func() {
			server, err := f.daemon.Ensure(ctx, host)
			out <- answer{server, err}
		}()
		return out
	}
	ctx, leave := context.WithCancel(context.Background())
	leaving := ask(ctx, f.host)
	f.reaches("version start")
	staying := ask(context.Background(), f.host)
	other := f.host
	other.SHA256 = strings.Repeat("0", 64)
	another := ask(context.Background(), other)
	time.Sleep(100 * time.Millisecond)
	leave()
	if got := <-leaving; refusal(got.err).Code != domain.DaemonStartUnknown {
		t.Error("the one that left: ", got)
	}
	f.write(f.host.Executable+".go", "")
	if got := <-staying; got.err != nil || got.server.Version != "1" {
		t.Error("the one that stayed: ", got)
	}
	if got := <-another; refusal(got.err).Code != domain.DaemonIdentityMismatch {
		t.Error("another host: ", got)
	}
	if f.asked() != "version start version" {
		t.Error(f.asked())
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
	f.refused(domain.DaemonUnavailable)
}

func TestCloseEndsTheCommandThatRuns(t *testing.T) {
	f := standDaemon(t)
	f.does("start", "exec sleep 20")
	out := make(chan error, 1)
	go func() { _, err := f.ensure(); out <- err }()
	f.reaches("version start")
	began := time.Now()
	f.closed()
	if err := <-out; refusal(err).Code != domain.DaemonStartUnknown || time.Since(began) > 10*time.Second {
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
	if err := f.daemon.Close(bounded); err != task.ErrUnknown || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
	f.closed()
	if err := <-out; refusal(err).Code != domain.DaemonStartUnknown {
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

func TestEnsureNamesTheProgramThatTheEntryScriptOfChatGPTRuns(t *testing.T) {
	f := standDaemon(t)
	program := f.app()
	server, err := f.ensure()
	sum := sha256.Sum256([]byte("signed program"))
	if err != nil || server.ManagedPath != program || server.ManagedDigest != hex.EncodeToString(sum[:]) || f.inspected != 1 {
		t.Error(server, err, f.inspected)
	}
}

func TestEnsureRefusesAnotherEntryScriptOrProgram(t *testing.T) {
	change := func(f *daemonFixture, err error) {
		if err != nil {
			f.t.Fatal(err)
		}
	}
	for name, given := range map[string]func(f *daemonFixture, entry, program string){
		"a changed byte of the script": func(f *daemonFixture, entry, _ string) {
			raw, err := os.ReadFile(entry)
			change(f, err)
			raw[len(raw)-2] ^= 1
			f.write(entry, string(raw))
		},
		"a script others may write": func(f *daemonFixture, entry, _ string) { change(f, os.Chmod(entry, 0o720)) },
		"no program":                func(f *daemonFixture, _, program string) { change(f, os.Remove(program)) },
		"a program that is a link": func(f *daemonFixture, _, program string) {
			change(f, os.Rename(program, program+".real"))
			change(f, os.Symlink(program+".real", program))
		},
		"a program in a linked folder": func(f *daemonFixture, _, program string) {
			folder := filepath.Dir(program)
			change(f, os.Rename(folder, folder+".real"))
			change(f, os.Symlink(folder+".real", folder))
		},
		"a program others may write": func(f *daemonFixture, _, program string) { change(f, os.Chmod(program, 0o720)) },
		"an unsigned program":        func(f *daemonFixture, _, _ string) { f.inspection = domain.Inspection{Verified: true} },
		"a script replaced between the two looks": func(f *daemonFixture, entry, _ string) {
			raw, err := os.ReadFile(entry)
			change(f, err)
			f.during = func() {
				change(f, os.Remove(entry))
				f.write(entry, string(raw))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			program := f.app()
			given(f, f.release()+"/bin/codex", program)
			f.refused(domain.DaemonIdentityMismatch)
		})
	}
}

// An installed release is not replaced by a start from another Codex, so the
// server may have another version than the Codex that asks.
func TestEnsureAdmitsAServerOfAnotherVersionThanTheAskingCodex(t *testing.T) {
	f := standDaemon(t)
	f.does("version", "echo '"+strings.Replace(f.answer("running"), "{", `{"cliVersion":"2",`, 1)+"'")
	if server, err := f.ensure(); err != nil || server.Version != "1" || f.asked() != "version" {
		t.Error(server, err, f.asked())
	}
}

// The command that replaces the executable is answered to nobody, and the file
// that took its name gets no command.
func TestEnsureGivesNoCommandToAReplacedExecutable(t *testing.T) {
	const replace = `printf '#!/bin/sh\necho "$3" >> "$0.replacement"\n' > "$0.new"; chmod 700 "$0.new"; mv "$0.new" "$0"`
	for name, tc := range map[string]struct{ version, start, code, asked string }{
		"during version":          {replace + "; exit 1", "", domain.DaemonIdentityMismatch, "version"},
		"during a stopped answer": {replace + `; echo '{"status":"stopped"}'`, "", domain.DaemonIdentityMismatch, "version"},
		"during start":            {`echo '{"status":"stopped"}'`, replace, domain.DaemonStartUnknown, "version start"},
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

// Only an answer or a socket that shows that nothing runs allows a start. A
// version command that fails says nothing by itself.
func TestEnsureStartsOnlyOnEvidenceThatNothingRuns(t *testing.T) {
	socket := func(f *daemonFixture) string { return domain.ControlSocket(f.home) }
	remove := func(f *daemonFixture) {
		if err := os.Remove(socket(f)); err != nil {
			f.t.Fatal(err)
		}
	}
	// deaf leaves a socket that nothing listens on.
	deaf := func(f *daemonFixture) {
		remove(f)
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket(f), Net: "unix"})
		if err != nil {
			f.t.Fatal(err)
		}
		listener.SetUnlinkOnClose(false)
		if err := errors.Join(listener.Close(), os.Chmod(socket(f), 0o700)); err != nil {
			f.t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		version string
		given   func(*daemonFixture)
		starts  int
	}{
		"an unfamiliar status":       {`echo '{"status":"starting"}'`, deaf, 0},
		"a failure while it listens": {"echo broken >&2; exit 2", func(*daemonFixture) {}, 0},
		"a refused connection":       {"exit 1", deaf, 1},
		"a missing socket":           {"exit 1", remove, 1},
		"a dangling link": {"exit 1", func(f *daemonFixture) {
			l := linked(f.t, socket(f))
			f.daemon.sockets.temporary = l.temporary
			if err := os.Remove(l.target); err != nil {
				f.t.Fatal(err)
			}
		}, 1},
		"a link to a missing folder": {"exit 1", func(f *daemonFixture) {
			l := linked(f.t, socket(f))
			f.daemon.sockets.temporary = l.temporary
			if err := os.RemoveAll(l.folder); err != nil {
				f.t.Fatal(err)
			}
		}, 1},
		"another link": {"exit 1", func(f *daemonFixture) {
			remove(f)
			if err := os.Symlink(f.root+"/elsewhere", socket(f)); err != nil {
				f.t.Fatal(err)
			}
		}, 0},
		"a file for a socket": {"exit 1", func(f *daemonFixture) {
			remove(f)
			f.write(socket(f), "")
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			tc.given(f)
			f.does("version", tc.version)
			f.does("start", "exit 3")
			code := domain.DaemonStartUnknown
			if tc.starts == 1 {
				code = domain.DaemonUnavailable
			}
			f.refused(code)
			if got := strings.Count(f.asked(), "start"); got != tc.starts {
				t.Error("started ", got, " times: ", f.asked())
			}
		})
	}
}

// What runs or is stored under the server's names changes during the proof: it is
// no one server, and nothing is started.
func TestEnsureRefusesAServerThatMovedDuringItsProof(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, move := range map[string]func(*daemonFixture){
		"another listener": func(f *daemonFixture) {
			path := domain.ControlSocket(f.home)
			must(f.t, os.Rename(path, path+".o"))
			listenAt(f.t, path)
		},
		"another release": func(f *daemonFixture) {
			current, next := domain.DaemonPackage(f.home)+"/current", domain.DaemonPackage(f.home)+"/releases/two"
			f.write(next+"/bin/codex", "managed")
			must(f.t, os.Remove(current))
			must(f.t, os.Symlink(next, current))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", f.says("running"))
			f.during = func() { move(f) }
			f.refused(domain.DaemonUnavailable)
			if f.inspected != 1 || f.asked() != "version" {
				t.Error(f.inspected, f.asked())
			}
		})
	}
}

// What start answers is not what is proven: the look after it is.
func TestEnsureProvesWhatVersionSaysAfterAStart(t *testing.T) {
	for name, tc := range map[string]struct{ after, code string }{
		"another server":   {`echo '{"status":"running"}'`, domain.DaemonIdentityMismatch},
		"nothing any more": {`echo '{"status":"notRunning"}'`, domain.DaemonUnavailable},
		"no clear answer":  {"echo hello", domain.DaemonStartUnknown},
		"a failure":        {"exit 1", domain.DaemonStartUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", `if grep -qx start "$0.asked"; then `+tc.after+`; else echo '{"status":"stopped"}'; fi`)
			f.refused(tc.code)
			if f.asked() != "version start version" {
				t.Error(f.asked())
			}
		})
	}
}

func TestEnsureBeginsNothingForAContextThatHasEnded(t *testing.T) {
	f := standDaemon(t)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	if _, err := f.daemon.Ensure(ctx, f.host); refusal(err).Code != domain.DaemonUnavailable {
		t.Error(err)
	}
	time.Sleep(300 * time.Millisecond)
	if f.asked() != "" {
		t.Error(f.asked())
	}
}

// A caller that leaves knows that it started nothing only before the start.
func TestEnsureTellsALeavingCallerWhetherAStartWasBegun(t *testing.T) {
	const held = `while [ ! -e "$0.go" ]; do sleep 0.01; done`
	for name, tc := range map[string]struct{ version, start, asked, code string }{
		"during version": {held, "", "version", domain.DaemonUnavailable},
		"during start":   {`echo '{"status":"stopped"}'`, held, "version start", domain.DaemonStartUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", tc.version)
			f.does("start", tc.start)
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			out := make(chan error, 1)
			go func() { _, err := f.daemon.Ensure(ctx, f.host); out <- err }()
			f.reaches(tc.asked)
			leave()
			if err := <-out; refusal(err).Code != tc.code {
				t.Error(err)
			}
			f.write(f.host.Executable+".go", "")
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
	server domain.Server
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
		server, found, err := f.daemon.Find(caller, f.host)
		out <- answered{server, found, err}
	}()
	select {
	case <-caller.joined:
	case <-time.After(5 * time.Second):
		f.t.Fatal("did not wait")
	}
	return out
}

func (f *daemonFixture) let() { f.write(f.host.Executable+".go", "") }

func TestFindStartsNothingWhereNothingRuns(t *testing.T) {
	for name, version := range map[string]string{"not running by its status": `echo '{"status":"notRunning"}'`, "a missing socket": "exit 1"} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			if version == "exit 1" {
				if err := os.Remove(domain.ControlSocket(f.home)); err != nil {
					t.Fatal(err)
				}
			}
			f.does("version", version)
			server, found, err := f.daemon.Find(context.Background(), f.host)
			if server != (domain.Server{}) || found || err != nil || f.asked() != "version" {
				t.Error(server, found, err, f.asked())
			}
		})
	}
}

func TestFindProvesARunningServerAsEnsureDoes(t *testing.T) {
	f := standDaemon(t)
	f.does("version", f.says("running"))
	server, found, err := f.daemon.Find(context.Background(), f.host)
	ensured, ensureErr := f.ensure()
	if err != nil || ensureErr != nil || !found || server != ensured || f.asked() != "version version" {
		t.Error(server, found, err, ensured, ensureErr, f.asked())
	}
	f.inspection = domain.Inspection{Verified: true, Team: "another"}
	f.write(f.release()+"/bin/codex", "another")
	if server, found, err := f.daemon.Find(context.Background(), f.host); found || server != (domain.Server{}) || refusal(err).Code != domain.DaemonIdentityMismatch {
		t.Error(server, found, err)
	}
}

func TestFindKeepsAnInconclusiveLookARefusal(t *testing.T) {
	f := standDaemon(t)
	f.does("version", "echo hello")
	if _, found, err := f.daemon.Find(context.Background(), f.host); found || refusal(err).Code != domain.DaemonStartUnknown || f.asked() != "version" {
		t.Error(found, err, f.asked())
	}
}

func TestAnEnsureThatSharedALookWithoutAServerStartsOne(t *testing.T) {
	f := standDaemon(t)
	f.does("version", f.after(waits+`echo '{"status":"notRunning"}'`))
	find := f.join(context.Background(), false)
	first, second := f.join(context.Background(), true), f.join(context.Background(), true)
	f.let()
	if got := <-find; got.found || got.err != nil {
		t.Error("find: ", got)
	}
	for _, ensured := range []<-chan answered{first, second} {
		if got := <-ensured; got.err != nil || got.server.Version != "1" {
			t.Error("ensure: ", got)
		}
	}
	if asked := f.asked(); !strings.HasPrefix(asked, "version version start version") || strings.Count(asked, "start") != 1 {
		t.Error(asked)
	}
}

func TestAnEnsureTakesAServerOrARefusalFromALook(t *testing.T) {
	for name, tc := range map[string]struct{ status, code string }{
		"a server":             {"running", ""},
		"an inconclusive look": {"starting", domain.DaemonStartUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", waits+f.says(tc.status))
			find, ensured := f.join(context.Background(), false), f.join(context.Background(), true)
			f.let()
			for _, out := range []<-chan answered{find, ensured} {
				got := <-out
				if tc.code == "" && (got.err != nil || got.server.Version != "1") || tc.code != "" && refusal(got.err).Code != tc.code {
					t.Error(got)
				}
			}
			if f.asked() != "version" {
				t.Error(f.asked())
			}
		})
	}
}

func TestAFindSharesAStartingFlight(t *testing.T) {
	for name, tc := range map[string]struct{ start, code, asked string }{
		"that brings a server": {"", "", "version start version"},
		"that fails":           {"exit 2", domain.DaemonUnavailable, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			start := tc.start
			if start == "" {
				start = f.says("started")
			}
			f.does("start", waits+start)
			ensured := f.join(context.Background(), true)
			f.reaches("version start")
			find := f.join(context.Background(), false)
			f.let()
			<-ensured
			got := <-find
			if tc.code == "" && (!got.found || got.server.Version != "1") || tc.code != "" && (got.found || refusal(got.err).Code != tc.code) {
				t.Error(got)
			}
			if f.asked() != tc.asked {
				t.Error(f.asked())
			}
		})
	}
}

// Only a flight that a Find shared can have begun a start.
func TestFindTellsALeavingCallerWhetherAStartWasBegun(t *testing.T) {
	for name, tc := range map[string]struct {
		shares      bool
		code, asked string
	}{
		"its own look":   {false, domain.DaemonUnavailable, "version"},
		"a shared start": {true, domain.DaemonStartUnknown, "version start"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			var ensured <-chan answered
			if tc.shares {
				f.does("start", waits+f.says("started"))
				ensured = f.join(context.Background(), true)
			} else {
				f.does("version", waits)
			}
			if tc.shares {
				f.reaches(tc.asked)
			}
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			find := f.join(ctx, false)
			f.reaches(tc.asked)
			leave()
			if got := <-find; got.found || refusal(got.err).Code != tc.code {
				t.Error(got)
			}
			f.let()
			if tc.shares {
				<-ensured
			}
		})
	}
}

func TestCloseEndsAFind(t *testing.T) {
	f := standDaemon(t)
	f.does("version", "exec sleep 20")
	find := f.join(context.Background(), false)
	f.reaches("version")
	began := time.Now()
	f.closed()
	// A cut look is the refusal that it is for an Ensure.
	if got := <-find; got.found || refusal(got.err).Code != domain.DaemonStartUnknown || time.Since(began) > 10*time.Second {
		t.Error(got, time.Since(began))
	}
	if _, found, err := f.daemon.Find(context.Background(), f.host); found || refusal(err).Code != domain.DaemonUnavailable || f.asked() != "version" {
		t.Error(found, err, f.asked())
	}
}

func TestFindBeginsNothingForAContextThatHasEnded(t *testing.T) {
	f := standDaemon(t)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	if _, found, err := f.daemon.Find(ctx, f.host); found || refusal(err).Code != domain.DaemonUnavailable {
		t.Error(found, err)
	}
	f.closed()
	if f.asked() != "" {
		t.Error(f.asked())
	}
}
