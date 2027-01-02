package connector

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/socket"
)

// ErrUnavailable is every refusal of a connector's endpoint.
var ErrUnavailable = errors.New("COMPUTER_CONNECTOR_UNAVAILABLE")

// socketOf is what the connector decides about the listener of one binding: its
// names, the shape of its endpoint and of the hello, and its refusal.
func socketOf(binding wire.ComputerConnectorBinding) socket.Endpoint {
	return socket.Endpoint{
		BuildID:    binding.BuildId,
		ProfileID:  binding.ProfileId,
		Generation: binding.BackendGeneration,
		Root:       "farol-mcp-",
		Socket:     "computer.sock",
		Launch:     "computer-go-launch.json",
		Valid: func(path, token string) bool {
			return envelope.ValidateValue("ComputerConnectorEndpoint", wire.ComputerConnectorEndpoint{
				Binding:    binding,
				SocketPath: path,
				Token:      token,
			}) == nil
		},
		Greet: func(raw []byte) (string, []byte, bool) {
			var hello wire.ComputerConnectorHello
			if wire.Validate("ComputerConnectorHello", raw) != nil || json.Unmarshal(raw, &hello) != nil || hello.Binding != binding {
				return "", nil, false
			}
			reply, err := json.Marshal(binding)
			return hello.Token, reply, err == nil
		},
		Unavailable: ErrUnavailable,
	}
}

// Listen starts connector endpoints that serve published methods alone, each
// connection as members makes it; nil serves every connection the same. The
// listener of a failed start is still returned and still answers.
func Listen(published socket.Published, members socket.Sessions) func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (Listener, error) {
	return func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (Listener, error) {
		listener, err := socket.Listen(ctx, socketOf(binding), published, methods, members)
		return Listener{listener: listener}, err
	}
}

// Listener is the shared listener under the connector's refusal. It wraps a nil
// listener too, that of a failed start.
type Listener struct {
	listener *socket.Listener
}

// Address is where the listener is reached, empty for a failed start.
func (l Listener) Address() (path, token string) {
	if l.listener == nil {
		return "", ""
	}
	return l.listener.Address()
}

// Close of a failed start has nothing to settle and says so.
func (l Listener) Close(ctx context.Context) error {
	if l.listener == nil {
		return ErrUnavailable
	}
	return l.listener.Close(ctx)
}

// Retire removes a closed listener's private files.
func (l Listener) Retire() {
	l.listener.Retire()
}

// PublishLaunch hands the one original launch publication to the wrapped
// listener. A failed start has no listener and refuses it.
func (l Listener) PublishLaunch(ctx context.Context, data []byte) (string, string, error) {
	if l.listener == nil {
		return "", "", ErrUnavailable
	}
	return l.listener.PublishLaunch(ctx, data)
}

// IDs mints the fresh identifiers of an Open.
type IDs struct{}

// NewID is one host-protocol identifier.
func (IDs) NewID() (string, error) {
	return envelope.NewID()
}

// MethodGroup answers one group of a slot's socket methods when it is asked.
type MethodGroup func() (map[string]envelope.Method, error)

// SocketMethods are the method groups of one slot's socket, in the order they
// are asked. A nil group is skipped.
type SocketMethods struct {
	Workspace    MethodGroup
	Verification MethodGroup
	// Reads are the reads of another module.
	Reads MethodGroup
	// Editing reports that the root has edits. Without them, or without the
	// report, neither the edits nor the commands are asked.
	Editing func() bool
	Edits   MethodGroup
	// Selected is the shell selected when it is asked and the group of the
	// commands over it. Without a shell the group is not asked.
	Selected func() (capabilityport.ShellSelection, MethodGroup)
	Log      MethodGroup
}

// Merge asks the groups and joins what they answer; a later group overrides an
// earlier one. The first error ends it and is returned as it is.
func (s SocketMethods) Merge() (map[string]envelope.Method, error) {
	methods := map[string]envelope.Method{}
	add := func(group MethodGroup) error {
		if group == nil {
			return nil
		}
		added, err := group()
		if err != nil {
			return err
		}
		maps.Copy(methods, added)
		return nil
	}
	for _, group := range []MethodGroup{s.Workspace, s.Verification, s.Reads} {
		if err := add(group); err != nil {
			return nil, err
		}
	}
	// Read after the groups above, and the shell after the edits.
	if s.Editing != nil && s.Editing() {
		if err := add(s.Edits); err != nil {
			return nil, err
		}
		if s.Selected != nil {
			if selected, group := s.Selected(); selected != nil {
				if err := add(group); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := add(s.Log); err != nil {
		return nil, err
	}
	return methods, nil
}

// Operations mints opaque IDs as the desktop wire spells them.
type Operations struct{}

func (Operations) NewID() (string, error) {
	return envelope.NewID()
}
