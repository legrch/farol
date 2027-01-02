//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestEnsureStartsOnlyWhatDoesNotRunAndProvesIt(t *testing.T) {
	for name, tc := range map[string]struct {
		version string
		start   string
		asked   string
	}{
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
			if err := syscall.Lstat(codex.ControlSocket(f.home), &socket); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte("managed"))
			want := codex.Server{
				Socket:        codex.ControlSocket(f.home),
				ManagedPath:   f.release() + "/bin/codex",
				ManagedDigest: hex.EncodeToString(sum[:]),
				Version:       "1",
				ServerIdentity: codex.ServerIdentity{
					Device: uint64(socket.Dev),
					Inode:  uint64(socket.Ino),
					Made:   socketNode(t, codex.ControlSocket(f.home)).Made,
				},
			}
			if err != nil || server != want || f.asked() != tc.asked {
				t.Error(server, err, f.asked())
			}
		})
	}
}

func TestEnsureRunsOneFlightAndALeavingCallerEndsOnlyItsWaiting(t *testing.T) {
	f := standDaemon(t)
	f.does("start", `while [ ! -e "$0.go" ]; do sleep 0.01; done`+"\n"+f.says("started"))
	type answer struct {
		server codex.Server
		err    error
	}
	ask := func(ctx context.Context, host clientport.CodexHost) <-chan answer {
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
	if got := <-leaving; refusal(got.err).Code != codex.DaemonStartUnknown {
		t.Error("the one that left: ", got)
	}
	f.write(f.host.Executable+".go", "")
	if got := <-staying; got.err != nil || got.server.Version != "1" {
		t.Error("the one that stayed: ", got)
	}
	if got := <-another; refusal(got.err).Code != codex.DaemonIdentityMismatch {
		t.Error("another host: ", got)
	}
	if f.asked() != "version start version" {
		t.Error(f.asked())
	}
}

func TestEnsureBeginsNothingForAContextThatHasEnded(t *testing.T) {
	f := standDaemon(t)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	if _, err := f.daemon.Ensure(ctx, f.host); refusal(err).Code != codex.DaemonUnavailable {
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
	for name, tc := range map[string]struct {
		version string
		start   string
		asked   string
		code    string
	}{
		"during version": {held, "", "version", codex.DaemonUnavailable},
		"during start":   {`echo '{"status":"stopped"}'`, held, "version start", codex.DaemonStartUnknown},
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

func TestEnsureProvesTheSocketBehindCodexsLink(t *testing.T) {
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			f := standDaemon(t)
			l := linked(t, codex.ControlSocket(f.home))
			f.daemon.sockets.Temporary = l.temporary
			tc.change(t, l)
			if tc.want != nil {
				f.refused(codex.DaemonIdentityMismatch)
				return
			}
			server, err := f.ensure()
			want := socketNode(t, l.target)
			if err != nil || server.Socket != l.link || server.Device != want.Device || server.Inode != want.Inode || server.Made != want.Made {
				t.Error(server, err)
			}
		})
	}
}
