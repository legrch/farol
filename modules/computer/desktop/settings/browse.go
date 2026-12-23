package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	publicationsvc "github.com/legrch/farol/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Browse is the desktop route of the four owner Settings reads. Each creates no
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

// Inspect maps the physical access of one directory.
func (a Browse) Inspect(ctx context.Context, in wire.ComputerSettingsInspectRequest) (*wire.ComputerSettingsInspectResponse, error) {
	if err := a.admit(ctx, "ComputerSettingsInspectRequest", in); err != nil {
		return nil, err
	}
	contract, err := a.open(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.Inspect(ctx, browsect.InspectRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, workspacect.StoreUnavailable()
	}
	response := &wire.ComputerSettingsInspectResponse{
		Publication: in.Publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root: rootToWire(result.Root), WritableByOthers: result.WritableFlag(),
	}
	if found := result.GitMetadata; found != nil {
		response.GitMetadata = &wire.ComputerSettingsGitMetadata{GitDirectory: found.GitDirectory, CommonDirectory: found.CommonDirectory}
	}
	return response, nil
}

// Snapshot maps the raw-byte identity of one file and returns no file body. It
// validates only the request before its refresh.
func (a Browse) Snapshot(ctx context.Context, in wire.ComputerSettingsSnapshotRequest) (*wire.ComputerSettingsSnapshotResponse, error) {
	if desktop.ValidateValue("ComputerSettingsSnapshotRequest", in) != nil {
		return nil, unread()
	}
	contract, err := a.open(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.Snapshot(ctx, browsect.SnapshotRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	return snapshotResponse(in.Publication, result)
}

// Search maps the bounded matches of one directory or file.
func (a Browse) Search(ctx context.Context, in wire.ComputerSettingsSearchRequest) (*wire.ComputerSettingsSearchResponse, error) {
	if err := a.admit(ctx, "ComputerSettingsSearchRequest", in); err != nil {
		return nil, err
	}
	contract, err := a.open(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	result, err := contract.Search(ctx, browsect.SearchRequest{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath, Pattern: in.Pattern})
	if err != nil {
		return nil, err
	}
	return searchResponse(in.Publication, result)
}

// Methods is the four read routes. They run concurrently, so a withdrawal is
// never queued behind a native read.
func (a Browse) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.settings.list":     browseMethod("ComputerSettingsListRequest", a.List),
		"computer.settings.inspect":  browseMethod("ComputerSettingsInspectRequest", a.Inspect),
		"computer.settings.search":   browseMethod("ComputerSettingsSearchRequest", a.Search),
		"computer.settings.snapshot": browseMethod("ComputerSettingsSnapshotRequest", a.Snapshot),
	}
}

// admit is what list, inspect and search require before they refresh. An ended
// context is the refresh's to refuse: only it knows whether the root is unknown.
func (a Browse) admit(ctx context.Context, shape string, in any) error {
	if ctx == nil || desktop.ValidateValue(shape, in) != nil || !a.Ready {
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
func browseMethod[In, Out any](shape string, read func(context.Context, In) (*Out, error)) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var body In
		if json.Unmarshal(r.Body, &body) != nil {
			return desktop.InvalidRequest()
		}
		value, err := read(ctx, body)
		// Checked first: a classified cause must not make an unknown root known.
		var uncertain *publicationsvc.Uncertain
		if errors.As(err, &uncertain) {
			return nil, err
		}
		var failure *browsect.Failure
		if errors.As(err, &failure) {
			return &desktop.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		var refusal *publicationsvc.Refusal
		if errors.As(err, &refusal) {
			return refused(refusal)
		}
		return desktop.Result(value, err)
	}}
}

// refused discloses a refusal whose own step claimed and wrote nothing, so the
// desktop stays usable. An earlier renewal in the same read was acknowledged:
// its effect is known, as it is when the native read then fails. A coded cause keeps its own outcome; any other means the
// authority is unavailable.
func refused(refusal *publicationsvc.Refusal) (*desktop.Outcome, error) {
	if out, unclassified := desktop.Result(nil, refusal); unclassified == nil {
		return out, nil
	}
	return &desktop.Outcome{Status: "refused", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
}

func rootToWire(r browsect.Root) wire.ComputerSettingsRoot {
	return wire.ComputerSettingsRoot{Path: r.Path, Device: r.Device, Inode: r.Inode}
}

// snapshotResponse refuses a snapshot over 262144 bytes.
func snapshotResponse(publication wire.ComputerAuthorityPublication, result *browsect.SnapshotResponse) (*wire.ComputerSettingsSnapshotResponse, error) {
	if result == nil || result.Bytes > 262144 {
		return nil, workspacect.StoreUnavailable()
	}
	return &wire.ComputerSettingsSnapshotResponse{Publication: publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath,
		Root: rootToWire(result.Root), Bytes: uint32(result.Bytes), Sha256: result.SHA256}, nil
}

// searchResponse refuses more than 100 matches.
func searchResponse(publication wire.ComputerAuthorityPublication, result *browsect.SearchResponse) (*wire.ComputerSettingsSearchResponse, error) {
	if result == nil || len(result.Matches) > 100 {
		return nil, workspacect.StoreUnavailable()
	}
	matches := make([]wire.ComputerSearchMatch, len(result.Matches))
	for i, match := range result.Matches {
		matches[i] = wire.ComputerSearchMatch{Path: match.Path, Line: strconv.FormatUint(match.Line, 10), Text: match.Text, Truncated: match.Truncated}
	}
	encoded, err := json.Marshal(matches)
	if err != nil {
		return nil, err
	}
	return &wire.ComputerSettingsSearchResponse{Publication: publication, WorkspaceId: result.WorkspaceID, RelativePath: result.RelativePath, Pattern: result.Pattern,
		Root: rootToWire(result.Root), Matches: encoded, ResultLimited: result.ResultLimited, ScanLimited: result.ScanLimited}, nil
}
