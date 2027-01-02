//go:build darwin || linux

package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
)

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
			f.does("version", strings.Replace(f.says("running"), codex.DaemonPackage(f.home)+"/current", f.root, 1))
		},
		"a link that leads outside": func(f *daemonFixture) {
			current := codex.DaemonPackage(f.home) + "/current"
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
		"no signature of OpenAI": func(f *daemonFixture) {
			f.inspection = codex.Inspection{
				Verified: true,
				Team:     "another",
			}
		},
		"no socket": func(f *daemonFixture) {
			if err := os.Remove(codex.ControlSocket(f.home)); err != nil {
				f.t.Fatal(err)
			}
		},
		"a file for a socket": func(f *daemonFixture) {
			if err := os.Remove(codex.ControlSocket(f.home)); err != nil {
				f.t.Fatal(err)
			}
			f.write(codex.ControlSocket(f.home), "")
		},
		"another executable": func(f *daemonFixture) { f.host.SHA256 = strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			f.does("version", f.says("running"))
			given(f)
			f.refused(codex.DaemonIdentityMismatch)
		})
	}
}

func TestEnsureMeasuresTheManagedFileThatIsThere(t *testing.T) {
	f := standDaemon(t)
	managed := f.release() + "/bin/codex"
	// Only a file that has settled keeps its digest.
	time.Sleep(boundaryclient.Settled + 100*time.Millisecond)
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
	time.Sleep(boundaryclient.Settled + 100*time.Millisecond)
	for range 2 {
		if _, err := f.ensure(); err != nil {
			t.Fatal(err)
		}
	}
	if f.inspected != 1 {
		t.Fatal("asked of an unchanged file ", f.inspected)
	}
	f.write(f.release()+"/bin/codex", "another")
	f.inspection = codex.Inspection{
		Verified: true,
		Team:     "another",
	}
	f.refused(codex.DaemonIdentityMismatch)
	f.refused(codex.DaemonIdentityMismatch)
	if f.inspected != 3 {
		t.Error("asked after a change ", f.inspected)
	}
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
		"an unsigned program":        func(f *daemonFixture, _, _ string) { f.inspection = codex.Inspection{Verified: true} },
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
			f.refused(codex.DaemonIdentityMismatch)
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
