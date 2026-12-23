package settings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	browsesvc "github.com/legrch/farol/modules/computer/app/services/browse"
	publicationsvc "github.com/legrch/farol/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

var errPublicationUnknown = errors.New("COMPUTER_PUBLICATION_UNKNOWN")

// Authority is the desktop route of the owner's authority publication and its
// deactivation. It creates no Chat, mutation, process, connector or Task
// capability.
type Authority struct {
	OwnerID, ComputerID string
	Deactivate          func(context.Context, string) (*wire.ComputerAuthorityDeactivateResponse, error)
	Publish             func(context.Context, string, wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error)
}

// Methods names the two publication methods. Neither is concurrent.
func (a Authority) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.authority.deactivate": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityDeactivateRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := a.Deactivate(ctx, r.OperationID)
			return desktop.Result(value, err)
		}},
		"computer.authority.publish": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityPublishRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.ComputerAuthorityPublishRequest
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			// Reject the closed existing projection before either root claim or native IO.
			if _, err := ParseApproval(body.Approval, a.OwnerID, a.ComputerID); err != nil {
				return desktop.InvalidRequest()
			}
			value, err := a.Publish(ctx, r.OperationID, body)
			return desktop.Result(value, err)
		}},
	}
}

// Publisher publishes and deactivates the owner's authority over one root.
type Publisher struct {
	OwnerID, ComputerID string
	Root                *publicationsvc.Service
	// Select derives what the publication carries for another owner from the
	// request and its parsed approval. Composition supplies it: the value
	// spans two modules.
	Select func(context.Context, wire.ComputerAuthorityPublishRequest, authority.Approval) (any, error)
}

// Deactivate withdraws the fence under operation.
func (p Publisher) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return deactivated(p.Root.Deactivate(ctx, publicationsvc.DeactivateCommand{OperationID: operation}))
}

// DeactivateAfterAdmission withdraws for the settings' writer, once the
// admission under way has ended or has taken too long.
func (p Publisher) DeactivateAfterAdmission(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return deactivated(p.Root.DeactivateAfterAdmission(ctx, publicationsvc.DeactivateCommand{OperationID: operation}))
}

func deactivated(out *publicationsvc.DeactivateResult, err error) (*wire.ComputerAuthorityDeactivateResponse, error) {
	if err != nil {
		return nil, err
	}
	return &wire.ComputerAuthorityDeactivateResponse{Fence: strconv.FormatUint(out.Fence, 10), StoreRevision: strconv.FormatUint(out.StoreRevision, 10)}, nil
}

// Publish publishes one approval under operation and returns its receipt.
func (p Publisher) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	out, err := p.Root.Publish(ctx, publicationsvc.PublishCommand{OperationID: operation, Prepare: func(ctx context.Context) (*publicationsvc.Prepared, error) {
		return p.prepare(ctx, in)
	}})
	if err != nil {
		return nil, err
	}
	receipt := publicationToWire(out.Publication)
	return &receipt, nil
}

// Approved publishes an approval the settings' writer derived from the saved
// document itself, so that no request has to be parsed back into it. The other
// owner's selection is made from the request's saved facts, as for a desktop.
func (p Publisher) Approved(ctx context.Context, operation string, approval authority.Approval, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	out, err := p.Root.Publish(ctx, publicationsvc.PublishCommand{OperationID: operation, Prepare: func(ctx context.Context) (*publicationsvc.Prepared, error) {
		if approval.OwnerID != p.OwnerID || approval.ComputerID != p.ComputerID {
			return nil, invalidApproval()
		}
		return p.selected(ctx, in, approval)
	}})
	if err != nil {
		return nil, err
	}
	receipt := publicationToWire(out.Publication)
	return &receipt, nil
}

// selected joins an approval with what the publication carries for Task.
func (p Publisher) selected(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (*publicationsvc.Prepared, error) {
	selected, err := p.Select(ctx, in, approval)
	if err != nil {
		return nil, err
	}
	return &publicationsvc.Prepared{Approval: approval, Task: selected, Fence: in.Fence,
		ExpectedRevision: in.ExpectedStoreRevision, SettingsRevision: in.SettingsRevision,
		Renewable: in.RenewableOwnerConsent != nil && *in.RenewableOwnerConsent}, nil
}

// prepare validates and parses one publication request under the effects
// gate, in its original order: the wire value, the approval, then the other
// owner's selection.
func (p Publisher) prepare(ctx context.Context, in wire.ComputerAuthorityPublishRequest) (*publicationsvc.Prepared, error) {
	if desktop.ValidateValue("ComputerAuthorityPublishRequest", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	approval, err := ParseApproval(in.Approval, p.OwnerID, p.ComputerID)
	if err != nil {
		return nil, err
	}
	return p.selected(ctx, in, approval)
}

// PublicationUnknown is the outcome of a publication whose Store effect may
// have happened.
func PublicationUnknown() error { return errPublicationUnknown }

// Source is the Settings authority of one root's current publication, as the
// root holds its parts when a call reads it.
type Source struct {
	Root *publicationsvc.Service
	// Approvals reports that the held Store has the protected owner read.
	Approvals bool
	Native    store.Workspace
	Clock     func() port.Clock
}

// Authority takes the Settings lease of the requested publication. It needs a
// native workspace and a Store with the owner approval read.
func (s Source) Authority(ctx context.Context, requested wire.ComputerAuthorityPublication) (*publicationsvc.Lease, error) {
	if !s.Approvals || s.Native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.Root.Lease(ctx, publicationsvc.LeaseQuery{Publication: publicationFromWire(requested)})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}

// Contract is the browsing contract under the requested publication.
func (s Source) Contract(ctx context.Context, requested wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
	current, err := s.Authority(ctx, requested)
	if err != nil {
		return nil, err
	}
	return browsect.New(browsesvc.New(current, s.Native, s.Clock())), nil
}

// Composable refuses a root composition without an identified owner, Computer
// and backend context, or without one of its concrete parts.
func Composable(peer wire.Context, ownerID, computerID string, present ...bool) error {
	if slices.Contains(present, false) || !desktop.ValidID(ownerID) || !desktop.ValidID(computerID) || desktop.ValidateValue("Context", peer) != nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}
