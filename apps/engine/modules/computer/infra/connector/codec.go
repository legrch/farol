package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The wire and the domain meet here. Each mapping is field for field and total;
// the wire form appears only where a request enters or a response, a file or a
// digest leaves.

// launchSchema names the form of the launch file.
const launchSchema = "farol-go-connector/1"

// BindingToWire is the wire's form of a binding.
func BindingToWire(b connectorwire.Binding) wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{BuildId: b.BuildID, ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
}

func bindingFromWire(b wire.ComputerConnectorBinding) connectorwire.Binding {
	return connectorwire.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration}
}

func openedFromWire(o wire.ComputerConnectorOpened) domain.Opened {
	e := o.Execution
	opened := domain.Opened{
		Endpoint: domain.Endpoint{
			Binding:    bindingFromWire(o.Endpoint.Binding),
			SocketPath: o.Endpoint.SocketPath, Token: o.Endpoint.Token,
		},
		Execution:            connectorwire.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation},
		AdmissionOperationID: o.AdmissionOperationId,
		Commands:             authority.Commands(o.Commands),
		ShellRefusal:         pointer(o.ShellRefusal, same),
		LaunchFile:           o.LaunchFile,
		LaunchSHA256:         o.LaunchSha256,
	}
	opened.CodexRead = SelectedRead(o.CodexRead)
	return opened
}

func endpointToWire(e domain.Endpoint) wire.ComputerConnectorEndpoint {
	return wire.ComputerConnectorEndpoint{Binding: BindingToWire(e.Binding), SocketPath: e.SocketPath, Token: e.Token}
}

// ExecutionToWire is the wire's form of an execution.
func ExecutionToWire(e connectorwire.Execution) wire.ComputerConnectorExecution {
	return wire.ComputerConnectorExecution{OwnerId: e.OwnerID, SessionId: e.SessionID, TaskId: e.TaskID, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantID, TurnId: e.TurnID, Generation: e.Generation}
}

// OpenedToWire is the wire's form of an opened connector.
func OpenedToWire(o domain.Opened) wire.ComputerConnectorOpened {
	return wire.ComputerConnectorOpened{Endpoint: endpointToWire(o.Endpoint), Execution: ExecutionToWire(o.Execution), AdmissionOperationId: o.AdmissionOperationID, Commands: string(o.Commands),
		ShellRefusal: pointer(o.ShellRefusal, same), CodexRead: pointer(o.CodexRead, codexReadToWire), LaunchFile: pointer(o.LaunchFile, same), LaunchSha256: pointer(o.LaunchSHA256, same)}
}

// SelectedRead is what an Open reports of a slot's selected read, none without
// one.
func SelectedRead(selected *wire.TaskSelectedCodexReadSelection) *domain.CodexRead {
	return pointer(selected, codexReadFromWire)
}

func codexReadFromWire(s wire.TaskSelectedCodexReadSelection) domain.CodexRead {
	b := s.Binding
	return domain.CodexRead{
		Binding: domain.CodexBinding{Provider: b.Provider, ProfileID: b.ProfileId, HostID: b.HostId, ProjectID: b.ProjectId, WorkspaceID: b.WorkspaceId,
			Project: rootFromWire(b.Project), Writer: rootFromWire(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
		ThreadID: s.Reference.ThreadId, TurnID: s.Reference.TurnId,
	}
}

func codexReadToWire(r domain.CodexRead) wire.TaskSelectedCodexReadSelection {
	b := r.Binding
	return wire.TaskSelectedCodexReadSelection{
		Binding: wire.TaskBinding{Provider: b.Provider, ProfileId: b.ProfileID, HostId: b.HostID, ProjectId: b.ProjectID, WorkspaceId: b.WorkspaceID,
			Project: rootToWire(b.Project), Writer: rootToWire(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
		Reference: wire.TaskCodexReadSelection{ThreadId: r.ThreadID, TurnId: r.TurnID},
	}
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

func same(v string) string { return v }

func rootToWire(r domain.CodexRoot) wire.TaskRoot {
	return wire.TaskRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

func rootFromWire(r wire.TaskRoot) domain.CodexRoot {
	return domain.CodexRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

// Codec is the host-edge shapes of an Open. LifecycleRoot reports whether a
// lifecycle root is a valid profile path, a rule composition owns.
type Codec struct{ LifecycleRoot func(string) bool }

var _ client.ConnectorCodec = Codec{}

// ValidLifecycleRoot applies the composed profile path rule.
func (c Codec) ValidLifecycleRoot(path string) bool { return c.LifecycleRoot(path) }

// ValidEndpoint reports whether the endpoint passes the wire schema.
func (Codec) ValidEndpoint(endpoint domain.Endpoint) bool {
	return shaped("ComputerConnectorEndpoint", endpointToWire(endpoint))
}

// ValidOpened reports whether the opened report passes the wire schema.
func (Codec) ValidOpened(opened domain.Opened) bool {
	return shaped("ComputerConnectorOpened", OpenedToWire(opened))
}

// shaped judges the bytes a peer would receive.
func shaped(name string, value any) bool {
	raw, err := json.Marshal(value)
	return err == nil && wire.Validate(name, raw) == nil
}

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root.
func (Codec) EncodeLaunch(opened domain.Opened, lifecycleRoot string) ([]byte, error) {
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
func (Shapes) Valid(name string, raw []byte) bool { return wire.Validate(name, raw) == nil }
