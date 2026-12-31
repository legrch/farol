// Package connector is the member side of the connector socket: it loads the
// launch file the engine published and speaks to the endpoint it names.
package connector

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// The codes of this side's own refusals. An answer of the engine keeps its own.
const (
	codeLaunch       = "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE"
	codeEndpoint     = "invalid_connector_endpoint"
	codeUnavailable  = "connector_unavailable"
	codeIdentity     = "wrong_backend_identity"
	codeCancelled    = "connector_call_cancelled"
	codeRequest      = "invalid_request"
	codeDuplicate    = "duplicate_operation_id"
	codeBusy         = "backpressure"
	codeWorking      = "COMPUTER_MCP_MEMBER_BUSY"
	codeLeft         = "connector_member_left"
	codeProtocol     = "connector_protocol_refused"
	codeViolation    = "connector_protocol_violation"
	codeTruncated    = "connector_truncated_frame"
	codeResponse     = "invalid_connector_response"
	codeCrossedID    = "crossed_response_id"
	codeCrossed      = "crossed_response_context"
	codeUncorrelated = "uncorrelated_effect_response"
	codeEnded        = "connector_transport_ended"
	codeTransport    = "connector_transport_failed"
	codeTimeout      = "response_timeout"
	codeClosed       = "connector_closed"
	codeAnswer       = "connector_answer_invalid"
)

// handshakeTime bounds the socket, the greeting and the handshake together.
const handshakeTime = 2 * time.Second

// maxHello is the largest first message the listener reads.
const maxHello = 8192

// Entry is the member side of the socket.
type Entry struct{ Timers client.Timers }

// IDs makes the identifiers that a connection shows to a client.
type IDs struct{}

// NewID is one random UUID.
func (IDs) NewID() (string, error) {
	return newID()
}

var (
	_ client.MemberEntry = Entry{}
	_ client.IDs         = IDs{}
	_ client.Member      = (*session)(nil)
)

// Open connects, greets the listener with the endpoint's token and makes the
// handshake. It sends each message once and keeps no token.
func (e Entry) Open(ctx context.Context, endpoint domain.Endpoint) (client.Member, error) {
	binding := BindingToWire(endpoint.Binding)
	offered, err := json.Marshal(wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: endpoint.SocketPath, Token: endpoint.Token})
	if err != nil || wire.Validate("ComputerConnectorEndpoint", offered) != nil ||
		!filepath.IsAbs(endpoint.SocketPath) || strings.ContainsRune(endpoint.SocketPath, 0) {
		return nil, failure.New(failure.Refused, codeEndpoint)
	}
	if ended := ctx.Err(); ended != nil {
		return nil, failure.Wrap(failure.Refused, codeCancelled, ended)
	}
	nonce, err := newID()
	if err != nil {
		return nil, failure.New(failure.Unavailable, codeUnavailable)
	}
	bounded, cancel := context.WithTimeout(ctx, handshakeTime)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(bounded, "unix", endpoint.SocketPath)
	if err != nil {
		// The cause names the socket and stays here.
		return nil, failure.Wrap(failure.Unavailable, codeUnavailable, bounded.Err())
	}
	// Ending the context closes the stream, which ends any read or write of it.
	stop := context.AfterFunc(bounded, func() { _ = conn.Close() })
	s := &session{conn: conn, timers: e.Timers, binding: binding, nonce: nonce, turn: make(chan struct{}, 1), pending: map[string]*pending{},
		changed: make(chan struct{}), done: make(chan struct{}), read: make(chan struct{})}
	err = s.greet(endpoint.Token)
	if !stop() && err == nil {
		err = failure.New(failure.Unavailable, codeUnavailable)
	}
	if err != nil {
		_ = conn.Close()
		if ended := bounded.Err(); ended != nil {
			return nil, failure.Wrap(failure.Unavailable, codeUnavailable, ended)
		}
		return nil, err
	}
	go s.receive()
	return s, nil
}

// greet is the listener's greeting and the handshake, before anything reads
// beside it. Neither has an effect, so no failure of them is unknown.
func (s *session) greet(token string) error {
	hello, err := json.Marshal(wire.ComputerConnectorHello{Binding: s.binding, Token: token})
	if err != nil || len(hello) > maxHello || wire.Validate("ComputerConnectorHello", hello) != nil {
		return failure.New(failure.Refused, codeEndpoint)
	}
	if ipc.WriteFrame(s.conn, hello) != nil {
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	raw, err := ipc.ReadFrame(s.conn)
	if err != nil {
		// The listener ends a greeting it does not accept without a word.
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	var bound wire.ComputerConnectorBinding
	if ipc.ValidateJSON(raw) != nil || wire.Validate("ComputerConnectorBinding", raw) != nil ||
		json.Unmarshal(raw, &bound) != nil || bound != s.binding {
		return failure.New(failure.Refused, codeIdentity)
	}
	body, err := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: bound.BuildId, ProfileId: bound.ProfileId})
	if err != nil {
		return failure.New(failure.Refused, codeEndpoint)
	}
	id := s.requestID(1)
	request, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: "core.handshake", Params: wire.Call{Body: body}})
	if err != nil || wire.Validate("Request", request) != nil {
		return failure.New(failure.Refused, codeEndpoint)
	}
	s.sequence = 1
	if ipc.WriteFrame(s.conn, request) != nil {
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	raw, err = ipc.ReadFrame(s.conn)
	if err != nil {
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	response, code := decode(raw)
	if code != "" || response.Id == nil || *response.Id != id || response.Result == nil || !s.correlates(response.Result, id, "") {
		return failure.New(failure.Refused, codeProtocol)
	}
	var identity wire.Identity
	if response.Result.Status != "ok" || wire.Validate("Identity", response.Result.Data) != nil || json.Unmarshal(response.Result.Data, &identity) != nil ||
		identity.ProtocolMajor != wire.ProtocolMajor || identity.ProtocolMinor != wire.ProtocolMinor || identity.BuildId != bound.BuildId ||
		identity.ProfileId != bound.ProfileId || identity.BackendGeneration != bound.BackendGeneration || identity.MaxFrameBytes != ipc.MaxFrameBytes {
		return failure.New(failure.Refused, codeIdentity)
	}
	s.capabilities = slices.Clone(identity.Capabilities)
	return nil
}

// newID is one random UUID.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
