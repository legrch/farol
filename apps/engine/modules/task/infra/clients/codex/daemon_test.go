//go:build darwin || linux

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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
	t.Cleanup(f.daemon.Close)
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
	f.does("version", "exit 1")
	f.does("start", f.says("started"))
	return f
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
		"not running by its exit":   {"echo 'not running' >&2; exit 1", "started", "version start"},
		"not running by its status": {`echo '{"status":"stopped"}'`, "alreadyRunning", "version start"},
		"running":                   {"running", "", "version"},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			if tc.version == "running" {
				tc.version = f.says("running")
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
				Version: "1", PID: 7, Device: uint64(socket.Dev), Inode: uint64(socket.Ino)}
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
	for name, given := range map[string]func(*daemonFixture){
		"another socket": func(f *daemonFixture) {
			f.does("start", strings.Replace(f.says("started"), "app-server-control.sock", "other.sock", 1))
		},
		"another home": func(f *daemonFixture) {
			f.does("start", strings.ReplaceAll(f.says("started"), f.home, f.root+"/other"))
		},
		"a managed path outside": func(f *daemonFixture) {
			f.does("start", strings.Replace(f.says("started"), domain.DaemonPackage(f.home)+"/current", f.root, 1))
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
	for name, tc := range map[string]struct{ version, start, code, asked string }{
		"a version that says nothing": {"echo hello", "", domain.DaemonStartUnknown, "version"},
		"a start that says nothing":   {"exit 1", "echo '{}'", domain.DaemonStartUnknown, "version start"},
		"a start that says too much":  {"exit 1", "head -c 70000 /dev/zero", domain.DaemonStartUnknown, "version start"},
		"a start that fails":          {"exit 1", "exit 2", domain.DaemonUnavailable, "version start"},
		"a start that starts nothing": {"exit 1", `echo '{"status":"stopped"}'`, domain.DaemonUnavailable, "version start"},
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
	if got := <-leaving; refusal(got.err).Code != domain.DaemonUnavailable {
		t.Error("the one that left: ", got)
	}
	f.write(f.host.Executable+".go", "")
	if got := <-staying; got.err != nil || got.server.PID != 7 {
		t.Error("the one that stayed: ", got)
	}
	if got := <-another; refusal(got.err).Code != domain.DaemonIdentityMismatch {
		t.Error("another host: ", got)
	}
	if f.asked() != "version start" {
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
	f.daemon.Close()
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
	f.daemon.Close()
	if err := <-out; refusal(err).Code != domain.DaemonStartUnknown || time.Since(began) > 10*time.Second {
		t.Error(err, time.Since(began))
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
