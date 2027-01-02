// Package socket serves published methods on a private Unix socket to processes of
// the same user.
package socket

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/server"
)

// errNoOwner answers for an endpoint whose owner gave no refusal of its own.
var errNoOwner = errors.New("listener without an owner's refusal")

// Endpoint is what the owner of one listener decides about it. The listener
// makes the private directory, the token and the socket, and proves the peer.
type Endpoint struct {
	// These values come from the already selected backend and the live owner. They
	// must never be reconstructed from an attachment's request body.
	BuildID    string
	ProfileID  string
	Generation string
	// Root starts the name of the private directory. Socket is its socket and
	// Launch the one file a launch publication writes there.
	Root   string
	Socket string
	Launch string
	// Valid accepts the path and the token as the owner publishes them.
	Valid func(path, token string) bool
	// Greet reads the first message of a connection, strict JSON of at most 8 KiB:
	// the token it carries, and the reply once the listener has compared that token.
	Greet func(hello []byte) (token string, reply []byte, ok bool)
	// Unavailable is the one error of every refusal of this listener.
	Unavailable error
}

func (e Endpoint) refusal() error {
	if e.Unavailable == nil {
		return errNoOwner
	}
	return e.Unavailable
}

// Published names what a listener may serve: each method with those that must be
// served beside it. A module gives its own list and Publish joins them.
type Published map[string][]string

// Publish joins the lists. A name that stands in more than one refuses them all.
func Publish(lists ...Published) (Published, error) {
	joined := make(Published)
	for _, list := range lists {
		for name, required := range list {
			if _, exists := joined[name]; exists {
				return nil, &envelope.MethodConflictError{Name: name}
			}
			joined[name] = slices.Clone(required)
		}
	}
	return joined, nil
}

// Sessions makes the methods of one connection out of the shared ones, and what
// runs once every call of that connection has returned.
type Sessions func(shared map[string]envelope.Method) (methods map[string]envelope.Method, ended func())

type listenerConfig struct {
	endpoint Endpoint
	path     string
	token    string
	// published is the closed list of the shared methods. Sessions may add a
	// connection's own methods, which the list does not check.
	published Published
	methods   map[string]envelope.Method
	// sessions is nil where every connection serves the shared methods as they are.
	sessions Sessions
}

// validateListener refuses a method that is unknown, not published or without a
// handler, and one that lacks what must be served beside it.
func validateListener(config listenerConfig) error {
	e := config.endpoint
	refused := e.refusal()
	if e.Unavailable == nil || e.Valid == nil || e.Greet == nil || !entryName(e.Root) || !entryName(e.Socket) || !entryName(e.Launch) || e.Socket == e.Launch ||
		!e.Valid(config.path, config.token) || len(config.methods) == 0 || len(config.methods) > len(config.published) {
		return refused
	}
	for name, method := range config.methods {
		required, published := config.published[name]
		if !published || !wire.KnownMethod(name) || method.Handle == nil {
			return refused
		}
		for _, other := range required {
			if config.methods[other].Handle == nil {
				return refused
			}
		}
	}
	return nil
}

// entryName reports a name of one entry in a directory. A star would be a
// pattern to the maker of the directory.
func entryName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/*\x00")
}

// serveConnection is called only after native same-user peer qualification.
// Attachment loss closes this stream, not a module-owned operation or process.
// Original handler owners retain possible effects and their uncertainty.
func serveConnection(ctx context.Context, stream net.Conn, config listenerConfig) error {
	defer stream.Close()
	refused := config.endpoint.refusal()
	if ctx == nil || ctx.Err() != nil || validateListener(config) != nil {
		return refused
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
		return refused
	}
	// Cap untrusted pre-auth allocation independently of ordinary 1 MiB frames.
	var header [4]byte
	if _, err := io.ReadFull(stream, header[:]); err != nil {
		return refused
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > 8192 {
		return refused
	}
	raw := make([]byte, size)
	_, err := io.ReadFull(stream, raw)
	if err != nil || ipc.ValidateJSON(raw) != nil {
		return refused
	}
	token, reply, ok := config.endpoint.Greet(raw)
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(config.token)) != 1 {
		return refused
	}
	if ipc.WriteFrame(stream, reply) != nil {
		return refused
	}
	if stream.SetDeadline(time.Time{}) != nil {
		return refused
	}
	methods := config.methods
	if config.sessions != nil {
		var ended func()
		methods, ended = config.sessions(config.methods)
		// Serve answers only after every call it started has returned.
		defer ended()
	}
	framed, err := server.New(server.Config{
		BuildID:    config.endpoint.BuildID,
		ProfileID:  config.endpoint.ProfileID,
		Generation: config.endpoint.Generation,
		Methods:    methods,
	})
	if err != nil {
		return refused
	}
	return framed.Serve(ctx, stream, stream)
}
