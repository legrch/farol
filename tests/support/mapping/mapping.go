// Package mapping turns the desktop wire's connector values into the domain's and
// back, field for field, for tests that hold one form and ask an owner in the
// other. It imports no package under test, so that package's own tests can
// check their mappings against it.
package mapping

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// PublicationFromWire is the domain's form of a publication.
func PublicationFromWire(p wire.ComputerAuthorityPublication) identity.Publication {
	return identity.Publication{
		Fence:              p.Fence,
		StoreRevision:      p.StoreRevision,
		SettingsRevision:   p.SettingsRevision,
		Generation:         p.Generation,
		ApprovalDigest:     p.ApprovalDigest,
		PublishOperationID: p.PublishOperationId,
	}
}

// PublicationToWire is the wire's form of a publication.
func PublicationToWire(p identity.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{
		Fence:              p.Fence,
		StoreRevision:      p.StoreRevision,
		SettingsRevision:   p.SettingsRevision,
		Generation:         p.Generation,
		ApprovalDigest:     p.ApprovalDigest,
		PublishOperationId: p.PublishOperationID,
	}
}

// BindingFromWire is the domain's form of a binding.
func BindingFromWire(b wire.ComputerConnectorBinding) identity.Binding {
	return identity.Binding{
		BuildID:             b.BuildId,
		ProfileID:           b.ProfileId,
		BackendGeneration:   b.BackendGeneration,
		RuntimeID:           b.RuntimeId,
		ConnectorGeneration: b.ConnectorGeneration,
	}
}

// EndpointFromWire is the domain's form of an endpoint.
func EndpointFromWire(e wire.ComputerConnectorEndpoint) connector.Endpoint {
	return connector.Endpoint{
		Binding:    BindingFromWire(e.Binding),
		SocketPath: e.SocketPath,
		Token:      e.Token,
	}
}

// ExecutionFromWire is the domain's form of an execution.
func ExecutionFromWire(e wire.ComputerConnectorExecution) identity.Execution {
	return identity.Execution{
		OwnerID:       e.OwnerId,
		SessionID:     e.SessionId,
		TaskID:        e.TaskId,
		TaskEpoch:     e.TaskEpoch,
		ParticipantID: e.ParticipantId,
		TurnID:        e.TurnId,
		Generation:    e.Generation,
	}
}

// OpenedFromWire is the domain's form of an opened connector. An optional value
// gets storage of its own.
func OpenedFromWire(o wire.ComputerConnectorOpened) connector.Opened {
	opened := connector.Opened{
		Endpoint:             EndpointFromWire(o.Endpoint),
		Execution:            ExecutionFromWire(o.Execution),
		AdmissionOperationID: o.AdmissionOperationId,
		Commands:             authority.Commands(o.Commands),
		ShellRefusal:         copied(o.ShellRefusal),
		LaunchFile:           copied(o.LaunchFile),
		LaunchSHA256:         copied(o.LaunchSha256),
	}
	return opened
}

func copied(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
