//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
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
	owner   uint32
}

type connectionBounds struct{ call, exited, ended, killed time.Duration }

var _ client.CodexConnections = (*Connections)(nil)

// NewConnections is inert. Each connection has a private folder of its own below
// the scratch root while it lasts.
func NewConnections(scratchRoot string) *Connections {
	return &Connections{scratch: scratchRoot, owner: uint32(os.Getuid()),
		bounds: connectionBounds{call: callBudget, exited: 250 * time.Millisecond, ended: 1500 * time.Millisecond, killed: time.Second}}
}

func failure(code string) error { return &domain.Failure{Code: code} }

// socket admits a control socket of this account, by its canonical name, that no
// other account may write to.
func (c *Connections) socket(path string) (string, error) {
	if !canonical(path) {
		return "", failure(domain.SocketInvalid)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", failure(unreachable(err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", failure(domain.SocketAlias)
	}
	native, known := info.Sys().(*syscall.Stat_t)
	if !known || info.Mode()&os.ModeSocket == 0 || native.Uid != c.owner || info.Mode().Perm()&0o022 != 0 {
		return "", failure(domain.SocketInvalid)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", failure(unreachable(err))
	}
	if real != path {
		return "", failure(domain.SocketInvalid)
	}
	return identity(native), nil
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
	owner    *Connections
	host     client.CodexHost
	socket   string
	stamp    gitMetadataStamp
	folder   string
	command  *exec.Cmd
	stream   *pipes
	ws       *websocket
	next     uint64
	ended    chan struct{}
	seen     bool // Its own exit was observed; written before ended closes.
	closing  sync.Once
	closeErr error
}

type pipes struct{ in, out *os.File }

func (p *pipes) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *pipes) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *pipes) Close() error                { return errors.Join(p.in.Close(), p.out.Close()) }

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
	if !canonical(c.scratch) {
		return "", task.ErrIdentity
	}
	if err := os.MkdirAll(c.scratch, 0o700); err != nil {
		return "", err
	}
	info, native, err := metadata(c.scratch)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || native.Uid != uint32(os.Getuid()) {
		return "", task.ErrIdentity
	}
	return os.MkdirTemp(c.scratch, "probe-route-")
}

func (c *connection) start() error {
	input, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer input.Close()
	read, output, err := os.Pipe()
	if err != nil {
		_ = write.Close()
		return err
	}
	defer output.Close()
	c.command = exec.Command(c.host.Executable, "app-server", "proxy", "--sock", c.host.Socket)
	c.command.Dir = c.folder
	c.command.Env = []string{"HOME=" + c.folder, "PATH=" + childPath, "NO_COLOR=1", "TERM=dumb"}
	// What it complains of goes nowhere: it may name the owner's work.
	c.command.Stdin, c.command.Stdout = input, output
	c.stream = &pipes{in: write, out: read}
	if err := c.command.Start(); err != nil {
		_ = c.stream.Close()
		return err
	}
	c.ws = newWebsocket(c.stream)
	go func() {
		_ = c.command.Wait()
		c.seen = c.command.ProcessState != nil
		close(c.ended)
	}()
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

// ask sends one of the three calls that approving a route needs, and none of them
// starts, steers or names work.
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
	asked := map[string]bool{}
	for range maxPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("project/list", map[string]any{"cursor": cursor, "limit": pageSize})
			return err
		}); err != nil {
			return nil, err
		}
		found, ok := projectsOf(page)
		if !ok {
			break
		}
		projects = append(projects, found...)
		if raw, present := page["nextCursor"]; !present || string(raw) == "null" {
			return projects, nil
		}
		following, _ := str(page, "nextCursor")
		if following == "" || asked[following] {
			break
		}
		asked[following], cursor = true, following
	}
	return nil, domain.RefuseRoute(domain.ProjectCatalogue)
}

func projectsOf(page map[string]json.RawMessage) ([]domain.Project, bool) {
	rows, ok := array(page, "data", maxMessageBytes)
	if !ok {
		return nil, false
	}
	projects := make([]domain.Project, 0, len(rows))
	for _, raw := range rows {
		row, err := parse(raw)
		id, named := str(row, "id")
		roots, listed := array(row, "roots", maxMessageBytes)
		if err != nil || !named || !providerID(id) || !listed {
			return nil, false
		}
		project := domain.Project{ID: id}
		for _, raw := range roots {
			root, _ := parse(raw)
			if path, is := str(root, "path"); is {
				project.Roots = append(project.Roots, path)
			}
		}
		projects = append(projects, project)
	}
	return projects, true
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

// Close ends exactly the proxy that this connection started, and answers whether
// its exit was seen.
func (c *connection) Close() error {
	c.closing.Do(func() {
		_ = c.stream.Close()
		if !c.gone(0) && !c.stopped(syscall.SIGTERM, c.owner.bounds.ended) && !c.stopped(syscall.SIGKILL, c.owner.bounds.killed) {
			c.closeErr = task.ErrUnknown
		} else if !c.seen {
			c.closeErr = task.ErrUnknown
		}
		_ = os.RemoveAll(c.folder)
	})
	return c.closeErr
}

func (c *connection) stopped(signal syscall.Signal, bound time.Duration) bool {
	if err := c.command.Process.Signal(signal); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return false
	}
	return c.gone(bound)
}

func (c *connection) gone(bound time.Duration) bool {
	if bound == 0 {
		select {
		case <-c.ended:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-c.ended:
		return true
	case <-timer.C:
		return false
	}
}
