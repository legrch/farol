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

// NewRouteConnections are the connections of the approval of a route, which
// have their private folders below the state directory.
func NewRouteConnections(stateDirectory string) *Connections {
	return NewConnections(filepath.Join(stateDirectory, "codex-route"))
}

func failure(code string) error {
	return &domain.Failure{Code: code}
}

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
