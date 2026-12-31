// Package workspace publishes independent in-process Computer read contracts.
// Wire parsing and decimal-string encoding belong to the Core adapter.
package workspace

import (
	"context"
	"slices"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// workspaces is what this contract asks of the workspace service.
type workspaces interface {
	AuthorizeReadDiagnostic(context.Context, workspacesvc.AuthorizeReadDiagnosticQuery) (*workspacesvc.AuthorizeReadDiagnosticResult, error)
	Read(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)
	List(context.Context, workspacesvc.ListQuery) (*workspacesvc.ListResult, error)
	Context(context.Context, workspacesvc.ContextQuery) (*workspacesvc.ContextResult, error)
	Inspect(context.Context, workspacesvc.InspectQuery) (*workspacesvc.InspectResult, error)
	Bootstrap(context.Context, workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error)
	Catalogue(context.Context, workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error)
	Search(context.Context, workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error)
}

type Contract struct{ service workspaces }

// Factory selects the trusted owner of one operation and takes one execution
// lease for it, once its request was parsed. What the request names is
// correlation: it proves no admission and selects no other root. A caller keeps
// no contract for its next operation.
type Factory[Request any] func(context.Context, Request) (*Contract, error)

func New(service workspaces) *Contract { return &Contract{service: service} }

// app is the service, or the nil one, which refuses a cancelled or invalid
// request before it needs its dependencies.
func (c *Contract) app() workspaces {
	if c.service == nil {
		return (*workspacesvc.Service)(nil)
	}
	return c.service
}

// Failure is safe to cross the module boundary. No raw native error is exposed.
type Failure struct {
	Code, Source, Retry string
	// Excluded says that an exclusion refuses the path.
	Excluded bool
}

func (f *Failure) Error() string { return f.Code + " (" + f.Source + ")" }

type Range struct {
	Offset uint64
	Length uint32
}
type Page struct {
	Offset, Size uint64
	NextOffset   *uint64
}
type ReadRequest struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Range                             *Range
}
type ReadResponse struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Text                              string
	Bytes                             uint64
	SHA256                            string
	FileSHA256                        string
	Page                              *Page
}

func (c *Contract) AuthorizeReadDiagnostic(ctx context.Context, request ReadRequest) (string, error) {
	input := workspacesvc.AuthorizeReadDiagnosticQuery{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch,
		ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath}
	if request.Range != nil {
		return "", workspace.Disclosed(authority.Fail("COMPUTER_INVALID_REQUEST", "contract"))
	}
	out, err := c.app().AuthorizeReadDiagnostic(ctx, input)
	if err != nil {
		return "", workspace.Disclosed(err)
	}
	if out == nil {
		return "", workspace.Disclosed(nil)
	}
	return out.Binding, nil
}

func (c *Contract) Read(ctx context.Context, request ReadRequest) (*ReadResponse, error) {
	app := workspacesvc.ReadQuery{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch,
		ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath}
	if request.Range != nil {
		app.Range = &workspacesvc.Range{Offset: request.Range.Offset, Length: request.Range.Length}
	}
	out, err := c.app().Read(ctx, app)
	if err != nil {
		return nil, workspace.Disclosed(err)
	}
	if out == nil {
		return nil, workspace.Disclosed(nil)
	}
	result := &ReadResponse{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantID: out.ParticipantID, TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID,
		RelativePath: out.RelativePath, Text: out.Text, Bytes: out.Bytes, SHA256: out.SHA256, FileSHA256: out.FileSHA256}
	if out.Page != nil {
		result.Page = &Page{Offset: out.Page.Offset, Size: out.Page.Size}
		if out.Page.NextOffset != nil {
			next := *out.Page.NextOffset
			result.Page.NextOffset = &next
		}
	}
	return result, nil
}

type ListRequest struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
}
type ListResponse struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Entries                           []string
	Truncated                         bool
	Unshown                           Unshown
}

// Unshown counts, by kind, what a listing or a search met and did not carry.
type Unshown struct {
	Links, HardLinks, Special, Unnamed uint32
	TooLarge, NotText                  uint32
	StoppedEarly                       bool
}

func (c *Contract) List(ctx context.Context, request ListRequest) (*ListResponse, error) {
	out, err := c.app().List(ctx, workspacesvc.ListQuery{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch,
		ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath})
	if err != nil {
		return nil, workspace.Disclosed(err)
	}
	if out == nil {
		return nil, workspace.Disclosed(nil)
	}
	return &ListResponse{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantID: out.ParticipantID, TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID,
		RelativePath: out.RelativePath, Entries: slices.Clone(out.Entries), Truncated: out.Truncated, Unshown: Unshown(out.Unshown)}, nil
}
