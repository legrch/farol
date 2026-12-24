// The connector transport authenticates an external MCP adapter to the same selected
// Go backend. It creates no approval, execution lease or module operation owner.
package desktop

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

var ErrConnectorUnavailable = errors.New("COMPUTER_CONNECTOR_UNAVAILABLE")

// Sessions makes the methods of one connection out of the shared ones, and what
// runs once every call of that connection has returned.
type Sessions func(shared map[string]Method) (methods map[string]Method, ended func())

type stopKey struct{}

// WithStop carries in a call's context what says whether a Stop stands against
// its connection, for a handler that still has something to send after the call
// was admitted.
func WithStop(ctx context.Context, stands func(context.Context) bool) context.Context {
	return context.WithValue(ctx, stopKey{}, stands)
}

// StopOf is that question for the call ctx was made for. Over a connection that
// carries none, no Stop stands.
func StopOf(ctx context.Context) func(context.Context) bool {
	if stands, ok := ctx.Value(stopKey{}).(func(context.Context) bool); ok {
		return stands
	}
	return func(context.Context) bool { return false }
}

type ConnectorConfig struct {
	// These values come from the already selected backend and live connector owner.
	// They must never be reconstructed from an attachment's request body.
	Endpoint wire.ComputerConnectorEndpoint
	Methods  map[string]Method
	// Sessions is nil where every connection serves the shared methods as they are.
	Sessions Sessions
}

// The trusted boot owner selects the complete process slice. This transport
// carries its handlers; it never creates a process owner.
var connectorProcessSlice = []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}

// A caller of a task effect must be able to find the project and the task, and
// to settle a lost answer by reading instead of repeating the effect.
var connectorHandoffReads = []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}

// connectorMethods is the closed list of the shared methods (ConnectorConfig.Methods).
// Each name maps to the methods that must be served beside it. Sessions may add
// a connection's own member methods, which this list does not check.
var connectorMethods = map[string][]string{
	"computer.workspace.search": nil, "computer.workspace.read": nil, "computer.workspace.list": nil,
	"computer.workspace.catalogue": nil, "computer.workspace.bootstrap": nil,
	"computer.connector.verify": nil, "computer.connector.catalogueverify": nil, "computer.connector.verification": nil,
	"computer.workspace.write": nil, "computer.workspace.edit": nil, "computer.workspace.remove": nil, "computer.workspace.mutation.read": nil,
	"computer.process.start": connectorProcessSlice, "computer.process.read": connectorProcessSlice, "computer.process.cancel": connectorProcessSlice,
	"task.codex.selected.read": nil,
	"task.handoff.catalogue":   nil, "task.handoff.list": nil, "task.handoff.status": nil, "task.handoff.result": nil, "task.handoff.operation": nil,
	"task.handoff.create": connectorHandoffReads, "task.handoff.message": connectorHandoffReads,
	"task.handoff.continue": connectorHandoffReads, "task.handoff.stop": connectorHandoffReads,
	"operation.log.append": nil, "operation.log.labels": nil, "operation.log.lookup": nil, "operation.log.flush": nil,
}

func validateConnectorConfig(config ConnectorConfig) error {
	raw, err := json.Marshal(config.Endpoint)
	if err != nil || wire.Validate("ComputerConnectorEndpoint", raw) != nil || len(config.Methods) == 0 || len(config.Methods) > len(connectorMethods) {
		return ErrConnectorUnavailable
	}
	for name, method := range config.Methods {
		required, known := connectorMethods[name]
		if !known || method.Handle == nil {
			return ErrConnectorUnavailable
		}
		for _, other := range required {
			if config.Methods[other].Handle == nil {
				return ErrConnectorUnavailable
			}
		}
	}
	return nil
}

// serveConnectorConnection is called only after native same-user peer qualification.
// Attachment loss closes this stream, not a module-owned operation or process.
// Original handler owners retain possible effects and their uncertainty.
func serveConnectorConnection(ctx context.Context, stream net.Conn, config ConnectorConfig) error {
	defer stream.Close()
	if ctx == nil || ctx.Err() != nil || validateConnectorConfig(config) != nil {
		return ErrConnectorUnavailable
	}
	stopped := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			_ = stream.Close()
		case <-stopped:
		}
	}()
	defer func() { close(stopped); <-done }()
	if stream.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return ErrConnectorUnavailable
	}
	// Cap untrusted pre-auth allocation independently of ordinary 1 MiB frames.
	var header [4]byte
	if _, err := io.ReadFull(stream, header[:]); err != nil {
		return ErrConnectorUnavailable
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > 8192 {
		return ErrConnectorUnavailable
	}
	raw := make([]byte, size)
	_, err := io.ReadFull(stream, raw)
	if err != nil || ipc.ValidateJSON(raw) != nil || wire.Validate("ComputerConnectorHello", raw) != nil {
		return ErrConnectorUnavailable
	}
	var hello wire.ComputerConnectorHello
	if json.Unmarshal(raw, &hello) != nil || hello.Binding != config.Endpoint.Binding || subtle.ConstantTimeCompare([]byte(hello.Token), []byte(config.Endpoint.Token)) != 1 {
		return ErrConnectorUnavailable
	}
	reply, err := json.Marshal(config.Endpoint.Binding)
	if err != nil || ipc.WriteFrame(stream, reply) != nil {
		return ErrConnectorUnavailable
	}
	if stream.SetDeadline(time.Time{}) != nil {
		return ErrConnectorUnavailable
	}
	b := config.Endpoint.Binding
	methods := config.Methods
	if config.Sessions != nil {
		var ended func()
		methods, ended = config.Sessions(config.Methods)
		// Serve answers only after every call it started has returned.
		defer ended()
	}
	server, err := New(Config{BuildID: b.BuildId, ProfileID: b.ProfileId, Generation: b.BackendGeneration, Methods: methods})
	if err != nil {
		return ErrConnectorUnavailable
	}
	return server.Serve(ctx, stream, stream)
}
