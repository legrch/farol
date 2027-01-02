//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	"github.com/legrch/farol/tests/support/standin"
)

func TestAttachRefusesAnotherSocket(t *testing.T) {
	r := run(t, "")
	at := func(name string) string { return filepath.Join(r.Root, name) }
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.WriteFile(at("file"), nil, 0o600))
	check(os.Symlink(r.Host.Socket, at("alias")))
	check(os.Mkdir(at("closed"), 0o700))
	check(os.Mkdir(at("real"), 0o700))
	check(os.Symlink(at("real"), at("through")))
	for _, name := range []string{"open", "real/s"} {
		listener, err := net.Listen("unix", at(name))
		check(err)
		t.Cleanup(func() { _ = listener.Close() })
	}
	check(os.Chmod(at("open"), 0o722))
	check(os.Chmod(at("closed"), 0))
	t.Cleanup(func() { _ = os.Chmod(at("closed"), 0o700) })
	for path, want := range map[string]string{
		"relative":      codex.SocketInvalid,
		"/":             codex.SocketInvalid,
		"/a\x00b":       codex.SocketInvalid,
		at("nothing"):   codex.SocketNotFound,
		at("closed/s"):  codex.SocketAccessDenied,
		at("file/s"):    codex.SocketUnchecked,
		at("alias"):     codex.SocketAlias,
		at("file"):      codex.SocketInvalid,
		at("open"):      codex.SocketInvalid,
		at("through/s"): codex.SocketInvalid,
	} {
		if path == at("closed/s") && os.Getuid() == 0 {
			continue // Root is denied nothing.
		}
		host := r.Host
		host.Socket = path
		if _, err := r.connections.Attach(context.Background(), host); refusal(err).Code != want {
			t.Errorf("%q answered %v", path, err)
		}
	}
	r.connections.sockets = boundaryclient.SocketsOf(uint32(os.Getuid()) + 1)
	if _, err := r.connections.Attach(context.Background(), r.Host); refusal(err).Code != codex.SocketInvalid {
		t.Error("another owner: ", err)
	}
	if _, err := os.Lstat(r.Host.Executable + ".started"); err == nil {
		t.Error("a proxy was started")
	}
}

func TestAttachStartsOnlyTheProvenExecutable(t *testing.T) {
	r := run(t, "")
	link, copied := filepath.Join(r.Root, "link"), filepath.Join(r.Root, "second")
	if err := os.Symlink(r.Host.Executable, link); err != nil {
		t.Fatal(err)
	}
	attempt := func(name string, change func(*clientport.CodexHost)) {
		t.Helper()
		host := r.Host
		change(&host)
		if _, err := r.connections.Attach(context.Background(), host); refusal(err).Code != codex.RouteUnavailable {
			t.Error(name, err)
		}
	}
	attempt("other bytes", func(h *clientport.CodexHost) { h.SHA256 = strings.Repeat("0", 64) })
	attempt("no digest", func(h *clientport.CodexHost) { h.SHA256 = "" })
	attempt("a link", func(h *clientport.CodexHost) { h.Executable = link })
	attempt("no home", func(h *clientport.CodexHost) { h.Home = "home" })
	if err := os.Link(r.Host.Executable, copied); err != nil {
		t.Fatal(err)
	}
	attempt("a second name", func(*clientport.CodexHost) {})
	if err := errors.Join(os.Remove(copied), os.Chmod(r.Host.Executable, 0o770)); err != nil {
		t.Fatal(err)
	}
	attempt("writable by a group", func(*clientport.CodexHost) {})
	if err := os.Chmod(r.Host.Executable, 0o600); err != nil {
		t.Fatal(err)
	}
	attempt("not executable", func(*clientport.CodexHost) {})
	if _, err := os.Lstat(r.Host.Executable + ".started"); err == nil {
		t.Error("it was started")
	}
	r.connections.scratch = "relative"
	if err := os.Chmod(r.Host.Executable, 0o700); err != nil {
		t.Fatal(err)
	}
	attempt("no scratch root", func(*clientport.CodexHost) {})
}

func TestAttachNamesWhyTheProxyFailed(t *testing.T) {
	initialize := func(value any) func(*running) {
		return func(r *running) { r.Said["initialize"] = func(map[string]any) any { return value } }
	}
	quick := func(r *running) { r.connections.bounds.call = 300 * time.Millisecond }
	for name, tc := range map[string]struct {
		proxy string
		given func(*running)
		want  string
	}{
		"exits":             {`exit 3`, nil, codex.ProxyExited},
		"crashes":           {`kill -9 $$`, nil, codex.ProxyExited},
		"no program":        {"", func(r *running) { r.bytes("#!/nothing/there\n") }, codex.ProxyLaunchFailed},
		"slow":              {`while :; do sleep 0.05; done`, quick, codex.ProxyTimeout},
		"slow and stubborn": {`trap '' TERM; while :; do sleep 0.05; done`, func(r *running) { quick(r); r.connections.bounds.ended = 100 * time.Millisecond }, codex.ProxyTimeout},
		"never answers":     {"", func(r *running) { quick(r); initialize(nil)(r) }, codex.ProxyTimeout},
		"another protocol":  {`echo hello; while :; do sleep 0.05; done`, nil, codex.ProxyProtocolError},
		"closes its pipes":  {`exec >&- <&-; while :; do sleep 0.05; done`, nil, codex.ProxyProtocolError},
		"goes silent":       {"", func(r *running) { delete(r.Said, "initialize") }, codex.ProxyPipeFailed},
		"another home":      {"", initialize(standin.Result(standin.IdentityOf("/other", "unix", "macos", "a"))), codex.ProxyInvalidIdentity},
		"another family":    {"", initialize(standin.Result(standin.IdentityOf("/fixture/home", "windows", "macos", "a"))), codex.ProxyInvalidIdentity},
		"another system":    {"", initialize(standin.Result(standin.IdentityOf("/fixture/home", "unix", "linux", "a"))), codex.ProxyInvalidIdentity},
		"no agent":          {"", initialize(standin.Result(standin.IdentityOf("/fixture/home", "unix", "macos", nil))), codex.ProxyInvalidIdentity},
		"refuses": {"", initialize([]map[string]any{{"error": map[string]any{
			"code":    -32600,
			"message": "private",
		}}}), codex.ProxyRPCError},
		"refuses without code": {"", initialize([]map[string]any{{"error": map[string]any{"message": "private"}}}), codex.ProxyProtocolError},
		"answers something else": {"", initialize([]map[string]any{{
			"id":     99,
			"result": map[string]any{},
		}}), codex.ProxyProtocolError},
		"answers nothing": {"", initialize([]map[string]any{{}}), codex.ProxyProtocolError},
		"no text":         {"", initialize([]byte{0x81, 1, 0xff}), codex.ProxyProtocolError},
		"too much":        {"", initialize(append([]byte{0x81, 127, 0, 0, 0, 0, 1, 0, 0, 0}, make([]byte, 256)...)), codex.ProxyProtocolError},
	} {
		t.Run(name, func(t *testing.T) {
			r := run(t, tc.proxy)
			if tc.given != nil {
				tc.given(r)
			}
			started := time.Now()
			if _, err := r.connections.Attach(context.Background(), r.Host); refusal(err) != (domain.CodexFailure{Code: tc.want}) {
				t.Errorf("answered %v", err)
			}
			if took := time.Since(started); took > 8*time.Second {
				t.Error("took ", took)
			}
			if tc.want != codex.ProxyLaunchFailed {
				r.clean()
			}
		})
	}
}

func TestAttachEndsWithItsCaller(t *testing.T) {
	r := run(t, `while :; do sleep 0.05; done`)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	if _, err := r.connections.Attach(ctx, r.Host); refusal(err).Code != codex.RouteUnavailable {
		t.Error(err)
	}
	r.clean()
}

// The server that was proven is the only one attached to: another one at the path
// is refused before a proxy starts.
func TestAttachRefusesAnotherServerThanTheProvenOne(t *testing.T) {
	r := run(t, "")
	proven := boundaryclient.ServerOf(r.Host.Socket)
	if proven == (codex.ServerIdentity{}) {
		t.Fatal("no identity")
	}
	other := proven
	other.Made++
	r.Host.Server = other
	if connection, err := r.connections.Attach(context.Background(), r.Host); err == nil || refusal(err).Code != codex.DaemonIdentityMismatch {
		if connection != nil {
			_ = connection.Close()
		}
		t.Fatal(err)
	}
	if _, err := os.Lstat(r.Host.Executable + ".started"); !os.IsNotExist(err) {
		t.Fatal("a proxy was started", err)
	}
	r.Host.Server = proven
	if err := r.attach().Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAttachReachesTheSocketBehindCodexsLink(t *testing.T) {
	codes := map[error]string{
		boundaryclient.ErrAlias:  codex.SocketAlias,
		boundaryclient.ErrSocket: codex.SocketInvalid,
		fs.ErrNotExist:           codex.SocketNotFound,
	}
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			r := run(t, "")
			l := linked(t, r.Host.Socket)
			tc.change(t, &l)
			r.connections.sockets = l
			if tc.want != nil {
				if _, err := r.connections.Attach(context.Background(), r.Host); refusal(err).Code != codes[tc.want] {
					t.Error(err)
				}
				if _, err := os.Lstat(r.Host.Executable + ".started"); err == nil {
					t.Error("a proxy was started")
				}
				return
			}
			attached := r.attach()
			if given, err := os.ReadFile(r.Host.Executable + ".socket"); err != nil || string(given) != l.target+"\n" {
				t.Errorf("the proxy was given %q, %v", given, err)
			}
			if err := attached.Same(context.Background()); err != nil {
				t.Error("the same server: ", err)
			}
			next := filepath.Dir(l.target) + "/n"
			listenAt(t, next)
			if err := os.Rename(next, l.target); err != nil {
				t.Fatal(err)
			}
			if err := attached.Same(context.Background()); refusal(err).Code != codex.SocketInvalid {
				t.Error("another server: ", err)
			}
		})
	}
}
