// Package mapping turns the desktop wire's connector values into the domain's and
// back, field for field, for tests that hold one form and ask an owner in the
// other. It imports no package under test, so that package's own tests can
// check their mappings against it.
package mapping

import (
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// PublicationFromWire is the domain's form of a publication.
func PublicationFromWire(p wire.ComputerAuthorityPublication) domain.Publication {
	return domain.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

// PublicationToWire is the wire's form of a publication.
func PublicationToWire(p domain.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
}

// OpenedFromWire is the domain's form of an opened connector. An optional value
// gets storage of its own.
func OpenedFromWire(o wire.ComputerConnectorOpened) domain.Opened {
	b, e := o.Endpoint.Binding, o.Execution
	opened := domain.Opened{
		Endpoint: domain.Endpoint{
			Binding:    domain.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration},
			SocketPath: o.Endpoint.SocketPath, Token: o.Endpoint.Token,
		},
		Execution:            domain.Execution{OwnerID: e.OwnerId, SessionID: e.SessionId, TaskID: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantID: e.ParticipantId, TurnID: e.TurnId, Generation: e.Generation},
		AdmissionOperationID: o.AdmissionOperationId,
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
