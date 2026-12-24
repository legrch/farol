package settings

import (
	"context"
	"encoding/json"
	"errors"

	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/apps/engine/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Browse is the desktop route of the owner Settings listing. It creates no
// Chat or Task admission. Refresh renews the owner approval before a read,
// Select returns the browsing contract under the requested publication and
// Ready reports a native workspace. A publicationsvc.Refusal from any of them is
// a refused outcome, a publicationsvc.Uncertain is always unknown, and any
// other unclassified error stays unknown.
type Browse struct {
	Ready   bool
	Refresh func(context.Context) error
	Select  func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error)
}

// List maps one directory listing.
func (a Browse) List(ctx context.Context, in wire.ComputerSettingsListRequest) (*wire.ComputerSettingsListResponse, error) {
	if err := a.admit(ctx, "ComputerSettingsListRequest", in); err != nil {
		return nil, err
	}
	contract, err := a.open(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.List(ctx, browsect.ListRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, workspacect.StoreUnavailable()
	}
	entries := result.Entries
	if entries == nil {
		entries = []string{}
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	return &wire.ComputerSettingsListResponse{
		Publication: in.Publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root: rootToWire(result.Root), Entries: encoded, Truncated: result.Truncated,
	}, nil
}

// Methods is the read route. It runs concurrently, so a withdrawal is never
// queued behind a native read.
func (a Browse) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"computer.settings.list": browseMethod("ComputerSettingsListRequest", a.List),
	}
}

// admit is what a listing requires before it refreshes. An ended
// context is the refresh's to refuse: only it knows whether the root is unknown.
func (a Browse) admit(ctx context.Context, shape string, in any) error {
	if ctx == nil || envelope.ValidateValue(shape, in) != nil || !a.Ready {
		return unread()
	}
	return nil
}

// unread is the refusal of the route's own checks, which precede the refresh.
func unread() error { return &publicationsvc.Refusal{Cause: workspacect.StoreUnavailable()} }

// open refreshes the approval before the authority is captured.
func (a Browse) open(ctx context.Context, publication wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
	if err := a.Refresh(ctx); err != nil {
		return nil, err
	}
	return a.Select(ctx, publication)
}

// browseMethod decodes one read and keeps a refusal of the read's code.
func browseMethod[In, Out any](shape string, read func(context.Context, In) (*Out, error)) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return envelope.InvalidRequest()
		}
		var body In
		if json.Unmarshal(r.Body, &body) != nil {
			return envelope.InvalidRequest()
		}
		value, err := read(ctx, body)
		// Checked first: a classified cause must not make an unknown root known.
		var uncertain *publicationsvc.Uncertain
		if errors.As(err, &uncertain) {
			return nil, err
		}
		var failure *browsect.Failure
		if errors.As(err, &failure) {
			return &envelope.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		var refusal *publicationsvc.Refusal
		if errors.As(err, &refusal) {
			return refused(refusal)
		}
		return envelope.Result(value, err)
	}}
}

// refused discloses a refusal whose own step claimed and wrote nothing, so the
// desktop stays usable. An earlier renewal in the same read was acknowledged:
// its effect is known, as it is when the native read then fails. A coded cause keeps its own outcome; any other means the
// authority is unavailable.
func refused(refusal *publicationsvc.Refusal) (*envelope.Outcome, error) {
	if out, unclassified := envelope.Result(nil, refusal); unclassified == nil {
		return out, nil
	}
	return &envelope.Outcome{Status: "refused", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
}

func rootToWire(r browsect.Root) wire.ComputerSettingsRoot {
	return wire.ComputerSettingsRoot{Path: r.Path, Device: r.Device, Inode: r.Inode}
}
