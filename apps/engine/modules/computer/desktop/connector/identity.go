// Package connector maps the connector hub's domain values to and from the
// generated desktop wire types. Each mapping is field for field and total; the
// wire form appears only where a request enters or a response or digest leaves.
package connector

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/socket"
)

func BindingFromWire(b wire.ComputerConnectorBinding) domain.Binding {
	return domain.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration}
}

func BindingToWire(b domain.Binding) wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{BuildId: b.BuildID, ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
}

func EndpointFromWire(e wire.ComputerConnectorEndpoint) domain.Endpoint {
	return domain.Endpoint{Binding: BindingFromWire(e.Binding), SocketPath: e.SocketPath, Token: e.Token}
}

func EndpointToWire(e domain.Endpoint) wire.ComputerConnectorEndpoint {
	return wire.ComputerConnectorEndpoint{Binding: BindingToWire(e.Binding), SocketPath: e.SocketPath, Token: e.Token}
}

func ExecutionFromWire(e wire.ComputerConnectorExecution) domain.Execution {
	return domain.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation}
}

func ExecutionToWire(e domain.Execution) wire.ComputerConnectorExecution {
	return wire.ComputerConnectorExecution{OwnerId: e.OwnerID, SessionId: e.SessionID, TaskId: e.TaskID, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantID, TurnId: e.TurnID, Generation: e.Generation}
}

func PublicationFromWire(p wire.ComputerAuthorityPublication) domain.Publication {
	return domain.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

func PublicationToWire(p domain.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
}

func rootFromWire(r wire.TaskRoot) domain.CodexRoot {
	return domain.CodexRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

func rootToWire(r domain.CodexRoot) wire.TaskRoot {
	return wire.TaskRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

func CodexReadFromWire(s wire.TaskSelectedCodexReadSelection) domain.CodexRead {
	b := s.Binding
	return domain.CodexRead{
		Binding: domain.CodexBinding{Provider: b.Provider, ProfileID: b.ProfileId, HostID: b.HostId, ProjectID: b.ProjectId, WorkspaceID: b.WorkspaceId,
			Project: rootFromWire(b.Project), Writer: rootFromWire(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
		ThreadID: s.Reference.ThreadId, TurnID: s.Reference.TurnId,
	}
}

func CodexReadToWire(r domain.CodexRead) wire.TaskSelectedCodexReadSelection {
	b := r.Binding
	return wire.TaskSelectedCodexReadSelection{
		Binding: wire.TaskBinding{Provider: b.Provider, ProfileId: b.ProfileID, HostId: b.HostID, ProjectId: b.ProjectID, WorkspaceId: b.WorkspaceID,
			Project: rootToWire(b.Project), Writer: rootToWire(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
		Reference: wire.TaskCodexReadSelection{ThreadId: r.ThreadID, TurnId: r.TurnID},
	}
}

// IdentityOf is the connector identity of the root's publication identity and
// the build, both read when called.
func IdentityOf(buildID func() string, identity func() repo.PublicationIdentity) func() client.ConnectorIdentity {
	return func() client.ConnectorIdentity {
		root := identity()
		return client.ConnectorIdentity{BuildID: buildID(), ProfileID: root.ProfileID, BackendGeneration: root.BackendGeneration,
			OwnerID: root.OwnerID, ComputerID: root.ComputerID}
	}
}

// Approval reads a publication's current approval through the root's authority
// over the wire form of that publication.
func Approval[L capability.CurrentOwnerApproval](authority func(context.Context, wire.ComputerAuthorityPublication) (L, error)) func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error) {
	return func(ctx context.Context, publication domain.Publication) (capability.CurrentOwnerApproval, error) {
		return authority(ctx, PublicationToWire(publication))
	}
}

// SelectedRead is what an Open reports of a slot's selected read, none without
// one.
func SelectedRead(selected *wire.TaskSelectedCodexReadSelection) *domain.CodexRead {
	return pointer(selected, CodexReadFromWire)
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

func text(v string) string { return v }

func OpenedFromWire(o wire.ComputerConnectorOpened) domain.Opened {
	return domain.Opened{Endpoint: EndpointFromWire(o.Endpoint), Execution: ExecutionFromWire(o.Execution), AdmissionOperationID: o.AdmissionOperationId,
		CodexRead: pointer(o.CodexRead, CodexReadFromWire), LaunchFile: pointer(o.LaunchFile, text), LaunchSHA256: pointer(o.LaunchSha256, text)}
}

func OpenedToWire(o domain.Opened) wire.ComputerConnectorOpened {
	return wire.ComputerConnectorOpened{Endpoint: EndpointToWire(o.Endpoint), Execution: ExecutionToWire(o.Execution), AdmissionOperationId: o.AdmissionOperationID,
		CodexRead: pointer(o.CodexRead, CodexReadToWire), LaunchFile: pointer(o.LaunchFile, text), LaunchSha256: pointer(o.LaunchSHA256, text)}
}

// ErrUnavailable is every refusal of a connector's endpoint.
var ErrUnavailable = errors.New("COMPUTER_CONNECTOR_UNAVAILABLE")

// socketOf is what the connector decides about the listener of one binding: its
// names, the shape of its endpoint and of the hello, and its refusal.
func socketOf(binding wire.ComputerConnectorBinding) socket.Endpoint {
	return socket.Endpoint{
		BuildID: binding.BuildId, ProfileID: binding.ProfileId, Generation: binding.BackendGeneration,
		Root: "farol-mcp-", Socket: "computer.sock", Launch: "computer-go-launch.json",
		Valid: func(path, token string) bool {
			return envelope.ValidateValue("ComputerConnectorEndpoint", wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: path, Token: token}) == nil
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
// connection as members makes it; nil serves every connection the same.
func Listen(published socket.Published, members socket.Sessions) func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error) {
	return func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (client.ConnectorTransport, error) {
		listener, err := socket.Listen(ctx, socketOf(binding), published, methods, members)
		return Listener{binding: BindingFromWire(binding), listener: listener}, err
	}
}

// Listener presents the shared listener as a domain endpoint. It wraps a nil
// listener too, so the endpoint of a failed start still answers.
type Listener struct {
	binding  domain.Binding
	listener *socket.Listener
}

// Endpoint of a failed start is the zero endpoint, which no Open accepts.
func (l Listener) Endpoint() domain.Endpoint {
	if l.listener == nil {
		return domain.Endpoint{}
	}
	path, token := l.listener.Address()
	return domain.Endpoint{Binding: l.binding, SocketPath: path, Token: token}
}

// Close of a failed start has nothing to settle and says so.
func (l Listener) Close(ctx context.Context) error {
	if l.listener == nil {
		return ErrUnavailable
	}
	return l.listener.Close(ctx)
}

// Retire removes a closed listener's private files.
func (l Listener) Retire() { l.listener.Retire() }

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
func (IDs) NewID() (string, error) { return envelope.NewID() }
