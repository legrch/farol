package connector

import (
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The wire and the domain meet here, field for field. The server's own mapping
// is an inbound adapter, which infrastructure does not import.

func bindingToWire(b domain.Binding) wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{BuildId: b.BuildID, ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
}

func openedFromWire(o wire.ComputerConnectorOpened) domain.Opened {
	b, e := o.Endpoint.Binding, o.Execution
	opened := domain.Opened{
		Endpoint: domain.Endpoint{
			Binding:    domain.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration},
			SocketPath: o.Endpoint.SocketPath, Token: o.Endpoint.Token,
		},
		Execution:            domain.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation},
		AdmissionOperationID: o.AdmissionOperationId,
		LaunchFile:           o.LaunchFile,
		LaunchSHA256:         o.LaunchSha256,
	}
	if o.CodexRead != nil {
		c := o.CodexRead.Binding
		opened.CodexRead = &domain.CodexRead{
			Binding: domain.CodexBinding{Provider: c.Provider, ProfileID: c.ProfileId, HostID: c.HostId, ProjectID: c.ProjectId, WorkspaceID: c.WorkspaceId,
				Project: rootFromWire(c.Project), Writer: rootFromWire(c.Writer), ModelAlias: c.ModelAlias, Model: c.Model, Effort: c.Effort, ConfigDigest: c.ConfigDigest},
			ThreadID: o.CodexRead.Reference.ThreadId, TurnID: o.CodexRead.Reference.TurnId,
		}
	}
	return opened
}

func rootFromWire(r wire.TaskRoot) domain.CodexRoot {
	return domain.CodexRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

// Shapes is the desktop wire's own list of forms.
type Shapes struct{}

// Valid says whether a JSON value has the named form.
func (Shapes) Valid(name string, raw []byte) bool { return wire.Validate(name, raw) == nil }
