package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The wire and the domain meet here. Each mapping is field for field and total;
// the wire form appears only where a request enters or a response, a file or a
// digest leaves.

// launchSchema names the form of the launch file.
const launchSchema = "farol-go-connector/1"

// BindingToWire is the wire's form of a binding.
func BindingToWire(b computerwire.Binding) wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{BuildId: b.BuildID, ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
}

func bindingFromWire(b wire.ComputerConnectorBinding) computerwire.Binding {
	return computerwire.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration}
}

func openedFromWire(o wire.ComputerConnectorOpened) connector.Opened {
	e := o.Execution
	opened := connector.Opened{
		Endpoint: connector.Endpoint{
			Binding:    bindingFromWire(o.Endpoint.Binding),
			SocketPath: o.Endpoint.SocketPath, Token: o.Endpoint.Token,
		},
		Execution:            computerwire.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation},
		AdmissionOperationID: o.AdmissionOperationId,
		Commands:             authority.Commands(o.Commands),
		ShellRefusal:         pointer(o.ShellRefusal, same),
		LaunchFile:           o.LaunchFile,
		LaunchSHA256:         o.LaunchSha256,
	}
	return opened
}

func endpointToWire(e connector.Endpoint) wire.ComputerConnectorEndpoint {
	return wire.ComputerConnectorEndpoint{Binding: BindingToWire(e.Binding), SocketPath: e.SocketPath, Token: e.Token}
}

// ExecutionToWire is the wire's form of an execution.
func ExecutionToWire(e computerwire.Execution) wire.ComputerConnectorExecution {
	return wire.ComputerConnectorExecution{OwnerId: e.OwnerID, SessionId: e.SessionID, TaskId: e.TaskID, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantID, TurnId: e.TurnID, Generation: e.Generation}
}

// OpenedToWire is the wire's form of an opened connector.
func OpenedToWire(o connector.Opened) wire.ComputerConnectorOpened {
	return wire.ComputerConnectorOpened{Endpoint: endpointToWire(o.Endpoint), Execution: ExecutionToWire(o.Execution), AdmissionOperationId: o.AdmissionOperationID, Commands: string(o.Commands),
		ShellRefusal: pointer(o.ShellRefusal, same), LaunchFile: pointer(o.LaunchFile, same), LaunchSha256: pointer(o.LaunchSHA256, same)}
}

// pointer maps an optional value, giving the result its own storage so
// no wire or domain value shares an optional field with the other.
func pointer[From, To any](p *From, convert func(From) To) *To {
	if p == nil {
		return nil
	}
	v := convert(*p)
	return &v
}

func same(v string) string {
	return v
}

// Codec is the host-edge shapes of an Open. LifecycleRoot reports whether a
// lifecycle root is a valid profile path, a rule composition owns.
type Codec struct{ LifecycleRoot func(string) bool }

var _ client.ConnectorCodec = Codec{}

// ValidLifecycleRoot applies the composed profile path rule.
func (c Codec) ValidLifecycleRoot(path string) bool {
	return c.LifecycleRoot(path)
}

// ValidEndpoint reports whether the endpoint passes the wire schema.
func (Codec) ValidEndpoint(endpoint connector.Endpoint) bool {
	return shaped("ComputerConnectorEndpoint", endpointToWire(endpoint))
}

// ValidOpened reports whether the opened report passes the wire schema.
func (Codec) ValidOpened(opened connector.Opened) bool {
	return shaped("ComputerConnectorOpened", OpenedToWire(opened))
}

// shaped judges the bytes a peer would receive.
func shaped(name string, value any) bool {
	raw, err := json.Marshal(value)
	return err == nil && wire.Validate(name, raw) == nil
}

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root.
func (Codec) EncodeLaunch(opened connector.Opened, lifecycleRoot string) ([]byte, error) {
	data, err := json.Marshal(struct {
		Schema        string                       `json:"schema"`
		Opened        wire.ComputerConnectorOpened `json:"opened"`
		LifecycleRoot string                       `json:"lifecycleRoot"`
	}{launchSchema, OpenedToWire(opened), lifecycleRoot})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Shapes is the desktop wire's own list of forms.
type Shapes struct{}

// Valid says whether a JSON value has the named form.
func (Shapes) Valid(name string, raw []byte) bool {
	return wire.Validate(name, raw) == nil
}
