//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Connections attaches to a running Codex to ask what a route may name, before
// there is a route. Unlike Client, which only works over an approved one and
// answers one outcome for everything that is wrong, it says which of the closed
// causes it was, for the owner to act on.
type Connections struct {
	scratch string
	bounds  connectionBounds
	sockets controlSockets
}

type connectionBounds struct{ call, exited, ended, killed time.Duration }

var _ client.CodexConnections = (*Connections)(nil)

// NewConnections is inert. Each connection has a private folder of its own below
// the scratch root while it lasts.
func NewConnections(scratchRoot string) *Connections {
	return &Connections{scratch: scratchRoot, sockets: socketsOf(uint32(os.Getuid())),
		bounds: connectionBounds{call: callBudget, exited: 250 * time.Millisecond, ended: 1500 * time.Millisecond, killed: time.Second}}
}

func failure(code string) error { return &domain.Failure{Code: code} }

// socket is the verified control socket of that path, or why there is none.
func (c *Connections) socket(path string) (controlSocket, error) {
	found, err := c.sockets.find(path)
	switch {
	case err == nil:
		return found, nil
	case errors.Is(err, errAlias):
		return controlSocket{}, failure(domain.SocketAlias)
	case errors.Is(err, errSocket):
		return controlSocket{}, failure(domain.SocketInvalid)
	}
	return controlSocket{}, failure(unreachable(err))
}

func unreachable(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return domain.SocketNotFound
	case errors.Is(err, fs.ErrPermission):
		return domain.SocketAccessDenied
	}
	return domain.SocketUnchecked
}

// executable reads the file in full and answers its stamp: it has the proven
// bytes, and is one that an approved route may start.
func executable(ctx context.Context, host client.CodexHost) (gitMetadataStamp, error) {
	info, native, err := metadata(host.Executable)
	if err != nil || !digest.Valid(host.SHA256) || !info.Mode().IsRegular() || native.Nlink != 1 || info.Mode().Perm()&0o111 == 0 ||
		info.Mode().Perm()&0o022 != 0 || native.Uid != uint32(os.Getuid()) && native.Uid != 0 || info.Size() <= 0 {
		return gitMetadataStamp{}, task.ErrIdentity
	}
	before, err := stamped(host.Executable)
	if err != nil {
		return gitMetadataStamp{}, err
	}
	boundary := nativeBoundary{read: &reading{}}
	if err := boundary.measure(ctx, Selection{ExecutablePath: host.Executable, ExecutableSHA256: host.SHA256}, info); err != nil {
		return gitMetadataStamp{}, err
	}
	if after, err := stamped(host.Executable); err != nil || after != before {
		return gitMetadataStamp{}, task.ErrIdentity
	}
	return before, nil
}

func stamped(path string) (gitMetadataStamp, error) {
	var named unix.Stat_t
	if err := unix.Lstat(path, &named); err != nil {
		return gitMetadataStamp{}, err
	}
	return gitMetadataIdentity(named), nil
}

// connection is one proxy that is asked one thing at a time. Whatever goes wrong
// on it ends it.
type connection struct {
	owner   *Connections
	host    client.CodexHost
	socket  controlSocket
	stamp   gitMetadataStamp
	folder  string
	command *exec.Cmd
	stream  *pipes
	ws      *websocket
	next    uint64
	// ended closes once the proxy's launcher has ended, which is not reaped yet.
	ended    chan struct{}
	closing  sync.Once
	closeErr error
}

// Attach starts the proxy of exactly that executable at exactly that socket. The
// proxy forwards bytes; it starts no Codex and owns none.
func (c *Connections) Attach(ctx context.Context, host client.CodexHost) (client.CodexConnection, error) {
	if !canonical(host.Home) {
		return nil, failure(domain.RouteUnavailable)
	}
	stamp, err := executable(ctx, host)
	if err != nil {
		return nil, failure(domain.RouteUnavailable)
	}
	socket, err := c.socket(host.Socket)
	if err != nil {
		return nil, err
	}
	if host.Server != (domain.ServerIdentity{}) && socket.server() != host.Server {
		return nil, failure(domain.DaemonIdentityMismatch)
	}
	folder, err := c.folder()
	if err != nil {
		return nil, failure(domain.RouteUnavailable)
	}
	attached := &connection{owner: c, host: host, socket: socket, stamp: stamp, folder: folder, next: 1, ended: make(chan struct{})}
	if err := attached.start(); err != nil {
		_ = os.RemoveAll(folder)
		return nil, failure(domain.ProxyLaunchFailed)
	}
	if err := attached.initialize(ctx); err != nil {
		if attached.Close() != nil {
			return nil, failure(domain.RouteUnavailable)
		}
		return nil, err
	}
	return attached, nil
}

// folder is private and new. Its name is one that the probe sweeps from the same
// scratch root, should this engine be killed before it removes it.
func (c *Connections) folder() (string, error) {
	if err := private(c.scratch); err != nil {
		return "", err
	}
	return os.MkdirTemp(c.scratch, "probe-route-")
}

// private makes a folder of this account that no other may enter, or refuses the
// one that is there.
func private(folder string) error {
	if !canonical(folder) {
		return task.ErrIdentity
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	info, native, err := metadata(folder)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || native.Uid != uint32(os.Getuid()) {
		return task.ErrIdentity
	}
	return nil
}

func (c *connection) initialize(ctx context.Context) error {
	return c.within(ctx, func() error {
		if err := c.ws.handshake(); err != nil {
			return err
		}
		said, err := c.ask("initialize", map[string]any{"clientInfo": map[string]any{"name": "farol-shared-handoff", "version": "1"},
			"capabilities": map[string]any{"experimentalApi": true}})
		if err != nil {
			return err
		}
		if _, named := str(said, "userAgent"); !named || !equals(said, "codexHome", c.host.Home) || !equals(said, "platformFamily", "unix") || !equals(said, "platformOs", "macos") {
			return failure(domain.ProxyInvalidIdentity)
		}
		return c.tell(map[string]any{"method": "initialized", "params": map[string]any{}})
	})
}

// within bounds one exchange. Its pipes are closed when the time is over, which
// ends every read and write of it.
func (c *connection) within(parent context.Context, exchange func() error) error {
	ctx, cancel := context.WithTimeout(parent, c.owner.bounds.call)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = c.stream.Close() })
	defer stop()
	err := exchange()
	if err == nil && ctx.Err() == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return failure(domain.ProxyTimeout)
	}
	if ctx.Err() != nil {
		return failure(domain.RouteUnavailable)
	}
	var known *domain.Failure
	if errors.As(err, &known) {
		return known
	}
	// A proxy that ends closes its pipes first: its exit is the better answer.
	select {
	case <-c.ended:
		return failure(domain.ProxyExited)
	case <-time.After(c.owner.bounds.exited):
	}
	if errors.Is(err, errProtocol) {
		return failure(domain.ProxyProtocolError)
	}
	return failure(domain.ProxyPipeFailed)
}

func (c *connection) tell(message map[string]any) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return protocolError()
	}
	return c.ws.send(1, raw)
}

// ask sends one of the calls that only read, and none of them starts, steers or
// names work.
func (c *connection) ask(method string, params map[string]any) (map[string]json.RawMessage, error) {
	id := c.next
	c.next++
	if err := c.tell(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		raw, err := c.ws.receive()
		if err != nil {
			return nil, err
		}
		message, err := parse(raw)
		if err != nil {
			return nil, err
		}
		from, hasID := message["id"]
		_, hasMethod := message["method"]
		_, hasResult := message["result"]
		_, hasError := message["error"]
		switch {
		case hasID && hasMethod:
			name, named := str(message, "method")
			if !named || hasResult || hasError || !rpcID(from) {
				return nil, protocolError()
			}
			// An answer could settle a question that Codex asks of its own owner.
			if consent(name) {
				continue
			}
			if err := c.tell(map[string]any{"id": from, "error": map[string]any{"code": -32601, "message": "Method not available"}}); err != nil {
				return nil, err
			}
		case !hasID:
		case string(from) != strconv.FormatUint(id, 10) || hasResult == hasError:
			return nil, protocolError()
		case hasError:
			refused, _ := object(message, "error")
			var code int64
			if number, present := refused["code"]; !present || json.Unmarshal(number, &code) != nil || string(number) == "null" {
				return nil, protocolError()
			}
			return nil, failure(domain.ProxyRPCError)
		default:
			// A result that is no object says nothing; its reader refuses it.
			result, _ := object(message, "result")
			return result, nil
		}
	}
}

// Projects are all projects with their roots. A list that is not one, does not
// end or is asked for twice is refused.
func (c *connection) Projects(ctx context.Context) ([]domain.Project, error) {
	var projects []domain.Project
	var cursor any
	asked, ids := map[string]bool{}, map[string]bool{}
	for range maxPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("project/list", map[string]any{"cursor": cursor, "limit": pageSize})
			return err
		}); err != nil {
			return nil, err
		}
		found, following, done, ok := projectPage(page, ids)
		if !ok {
			break
		}
		projects = append(projects, found...)
		if done {
			return projects, nil
		}
		if asked[following] {
			break
		}
		asked[following], cursor = true, following
	}
	return nil, domain.RefuseRoute(domain.ProjectCatalogue)
}

// Models are all models, hidden ones included. A list that is not one, does not
// end or is asked for twice is refused.
func (c *connection) Models(ctx context.Context) ([]domain.RuntimeModel, error) {
	var models []domain.RuntimeModel
	cursor := ""
	asked, ids, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for range maxModelPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("model/list", modelParams(cursor))
			return err
		}); err != nil {
			return nil, err
		}
		found, following, done, err := modelPage(page, ids, names)
		if err != nil {
			break
		}
		models = append(models, found...)
		if done {
			return models, nil
		}
		if asked[following] {
			break
		}
		asked[following], cursor = true, following
	}
	return nil, failure(domain.ProxyProtocolError)
}

// Thread reads where one thread works, without its turns.
func (c *connection) Thread(ctx context.Context, id string) (domain.Thread, error) {
	var said map[string]json.RawMessage
	if err := c.within(ctx, func() (err error) {
		said, err = c.ask("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		return err
	}); err != nil {
		return domain.Thread{}, err
	}
	thread, _ := object(said, "thread")
	found, _ := str(thread, "id")
	project, _ := str(thread, "projectId")
	directory, _ := str(thread, "cwd")
	if found != id || project == "" || directory == "" {
		return domain.Thread{}, failure(domain.ObservationRefused)
	}
	return domain.Thread{ID: found, ProjectID: project, Directory: directory}, nil
}

// Same measures the names again: the proven executable was the one that ran, and
// the one behind the socket was the one that answered.
func (c *connection) Same(ctx context.Context) error {
	if ctx.Err() != nil {
		return failure(domain.RouteUnavailable)
	}
	socket, err := c.owner.socket(c.host.Socket)
	if err != nil {
		return err
	}
	if socket != c.socket {
		return failure(domain.SocketInvalid)
	}
	if stamp, err := stamped(c.host.Executable); err != nil || stamp != c.stamp {
		return failure(domain.RouteUnavailable)
	}
	return nil
}
