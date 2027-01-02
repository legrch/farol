//go:build darwin || linux

package daemon

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Only an answer or a socket that shows that nothing runs allows a start. A
// version command that fails says nothing by itself.
func TestEnsureStartsOnlyOnEvidenceThatNothingRuns(t *testing.T) {
	socket := func(f *daemonFixture) string { return codex.ControlSocket(f.home) }
	remove := func(f *daemonFixture) {
		if err := os.Remove(socket(f)); err != nil {
			f.t.Fatal(err)
		}
	}
	// deaf leaves a socket that nothing listens on.
	deaf := func(f *daemonFixture) {
		remove(f)
		listener, err := net.ListenUnix("unix", &net.UnixAddr{
			Name: socket(f),
			Net:  "unix",
		})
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
			f.daemon.sockets.Temporary = l.temporary
			if err := os.Remove(l.target); err != nil {
				f.t.Fatal(err)
			}
		}, 1},
		"a link to a missing folder": {"exit 1", func(f *daemonFixture) {
			l := linked(f.t, socket(f))
			f.daemon.sockets.Temporary = l.temporary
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
			code := codex.DaemonStartUnknown
			if tc.starts == 1 {
				code = codex.DaemonUnavailable
			}
			f.refused(code)
			if got := strings.Count(f.asked(), "start"); got != tc.starts {
				t.Error("started ", got, " times: ", f.asked())
			}
		})
	}
}

func TestEnsureAsksAfterACutStartBeforeItStartsAgain(t *testing.T) {
	f := standDaemon(t)
	f.daemon.bounds.start = 300 * time.Millisecond
	f.does("version", `echo '{"status":"stopped"}'`)
	f.does("start", "exec sleep 10")
	f.refused(codex.DaemonStartUnknown)
	f.does("version", "echo starting")
	f.refused(codex.DaemonStartUnknown)
	f.does("version", f.says("running"))
	if _, err := f.ensure(); err != nil || f.asked() != "version start version version" {
		t.Error(err, f.asked())
	}
}

// What start answers is not what is proven: the look after it is.
func TestEnsureProvesWhatVersionSaysAfterAStart(t *testing.T) {
	for name, tc := range map[string]struct {
		after string
		code  string
	}{
		"another server":   {`echo '{"status":"running"}'`, codex.DaemonIdentityMismatch},
		"nothing any more": {`echo '{"status":"notRunning"}'`, codex.DaemonUnavailable},
		"no clear answer":  {"echo hello", codex.DaemonStartUnknown},
		"a failure":        {"exit 1", codex.DaemonStartUnknown},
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
			path := codex.ControlSocket(f.home)
			must(f.t, os.Rename(path, path+".o"))
			listenAt(f.t, path)
		},
		"another release": func(f *daemonFixture) {
			current, next := codex.DaemonPackage(f.home)+"/current", codex.DaemonPackage(f.home)+"/releases/two"
			f.write(next+"/bin/codex", "managed")
			must(f.t, os.Remove(current))
			must(f.t, os.Symlink(next, current))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", f.says("running"))
			f.during = func() { move(f) }
			f.refused(codex.DaemonUnavailable)
			if f.inspected != 1 || f.asked() != "version" {
				t.Error(f.inspected, f.asked())
			}
		})
	}
}

func TestEnsureReadsTheObjectAmongLogLinesOfBothStreams(t *testing.T) {
	for name, stream := range map[string]string{
		"output": "",
		"errors": " >&2",
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			other := map[string]string{
				"":     " >&2",
				" >&2": "",
			}[stream]
			f.does("start", "echo 'Installing daemon from CLI version 1'"+other+"\necho '{\"stage\":\"a\",\"event\":\"b\"}'"+other+"\n"+f.says("started")+stream)
			if _, err := f.ensure(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestEnsureRefusesWhatItCannotRead(t *testing.T) {
	const stopped = `echo '{"status":"stopped"}'`
	for name, tc := range map[string]struct {
		version string
		start   string
		code    string
		asked   string
	}{
		"a version that says nothing": {"echo hello", "", codex.DaemonStartUnknown, "version"},
		"a start that says nothing":   {stopped, "echo '{}'", codex.DaemonStartUnknown, "version start"},
		"a start that says too much":  {stopped, "head -c 70000 /dev/zero", codex.DaemonStartUnknown, "version start"},
		"a start that fails":          {stopped, "exit 2", codex.DaemonUnavailable, "version start"},
		"a start that starts nothing": {stopped, `echo '{"status":"stopped"}'`, codex.DaemonUnavailable, "version start"},
		"an unfamiliar start":         {stopped, `echo '{"status":"starting"}'`, codex.DaemonStartUnknown, "version start"},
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
