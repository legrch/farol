// Package mapping turns the desktop wire's connector values into the domain's and
// back, field for field, for tests that hold one form and ask an owner in the
// other. It imports no package under test, so that package's own tests can
// check their mappings against it.
package mapping

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// PublicationFromWire is the domain's form of a publication.
func PublicationFromWire(p wire.ComputerAuthorityPublication) connectorwire.Publication {
	return connectorwire.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

// PublicationToWire is the wire's form of a publication.
func PublicationToWire(p connectorwire.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
}

// BindingFromWire is the domain's form of a binding.
func BindingFromWire(b wire.ComputerConnectorBinding) connectorwire.Binding {
	return connectorwire.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration}
}

// EndpointFromWire is the domain's form of an endpoint.
func EndpointFromWire(e wire.ComputerConnectorEndpoint) domain.Endpoint {
	return domain.Endpoint{Binding: BindingFromWire(e.Binding), SocketPath: e.SocketPath, Token: e.Token}
}

// ExecutionFromWire is the domain's form of an execution.
func ExecutionFromWire(e wire.ComputerConnectorExecution) connectorwire.Execution {
	return connectorwire.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation}
}

// OpenedFromWire is the domain's form of an opened connector. An optional value
// gets storage of its own.
func OpenedFromWire(o wire.ComputerConnectorOpened) domain.Opened {
	opened := domain.Opened{
		Endpoint:             EndpointFromWire(o.Endpoint),
		Execution:            ExecutionFromWire(o.Execution),
		AdmissionOperationID: o.AdmissionOperationId,
		Commands:             authority.Commands(o.Commands),
		ShellRefusal:         copied(o.ShellRefusal),
		LaunchFile:           copied(o.LaunchFile),
		LaunchSHA256:         copied(o.LaunchSha256),
	}
	if o.CodexRead != nil {
		c, reference := o.CodexRead.Binding, o.CodexRead.Reference
		opened.CodexRead = &domain.CodexRead{
			Binding: domain.CodexBinding{Provider: c.Provider, ProfileID: c.ProfileId, HostID: c.HostId, ProjectID: c.ProjectId, WorkspaceID: c.WorkspaceId,
				Project: root(c.Project), Writer: root(c.Writer), ModelAlias: c.ModelAlias, Model: c.Model, Effort: c.Effort, ConfigDigest: c.ConfigDigest},
			ThreadID: reference.ThreadId, TurnID: reference.TurnId,
		}
	}
	return opened
}

func root(r wire.TaskRoot) domain.CodexRoot {
	return domain.CodexRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

func copied(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
