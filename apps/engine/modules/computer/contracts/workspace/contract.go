// Package workspace publishes independent in-process Computer read contracts.
// Wire parsing and decimal-string encoding belong to the Core adapter.
package workspace

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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
	Code, Source, Retry, Stage, Reason, DiagnosticBinding string
	// Excluded says that an exclusion refuses the path.
	Excluded bool
}

func (f *Failure) Error() string { return f.Code + " (" + f.Source + ")" }

// StoreUnavailable is the boundary failure for an authority store that cannot
// answer. It names no native cause and never authorizes a retry.
func StoreUnavailable() error {
	return &Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}
}

// Refusal is the boundary form of an error a consumer took from the workspace
// application service itself: only allowlisted codes, sources and path-free
// diagnostics cross. err must not be nil.
func Refusal(err error) error { return failure(err) }

func failure(err error) error {
	var classified *authority.Failure
	if errors.As(err, &classified) && codes[classified.Code] && sources[classified.Source] {
		out := &Failure{Code: classified.Code, Source: classified.Source, Retry: "never", Excluded: classified.Excluded}
		// Both fields and their association are allowlisted. Unknown and private
		// native details stay absent, including on other error codes or sources.
		if classified.Code == "WORKSPACE_PATH_REFUSED" && classified.Source == "native-workspace" && SafePathReason(classified.Stage, classified.Reason) {
			out.Stage, out.Reason = classified.Stage, classified.Reason
			if len(classified.DiagnosticBinding) == 64 {
				if _, err := hex.DecodeString(classified.DiagnosticBinding); err == nil {
					out.DiagnosticBinding = classified.DiagnosticBinding
				}
			}
		}
		return out
	}
	return &Failure{Code: "WORKSPACE_HELPER_FAILED", Source: "native-workspace", Retry: "never"}
}

// SafePathReason is the complete set of path-free diagnostic pairs.
func SafePathReason(stage, reason string) bool {
	return authority.SafeWorkspaceReadDiagnostic(stage, reason)
}

var codes = map[string]bool{
	"COMPUTER_WORKSPACE_CATALOGUE_INVALID": true, "COMPUTER_WORKSPACE_CONTEXT_CHANGED": true, "COMPUTER_CONTRACT_INVALID": true,
	"COMPUTER_INSTRUCTION_DEPTH_LIMIT": true, "COMPUTER_INSTRUCTIONS_CHANGED": true, "COMPUTER_INSTRUCTION_BYTE_LIMIT": true,
	"AUTHORITY_OWNER_MISMATCH": true, "AUTHORITY_TASK_MISMATCH": true, "AUTHORITY_COMPUTER_MISMATCH": true,
	"AUTHORITY_EXPIRED": true, "AUTHORITY_INFLATION_DENIED": true, "AUTHORITY_CAPABILITY_DENIED": true, "AUTHORITY_PATH_DENIED": true,
	"AUTHORITY_NETWORK_DENIED": true, "AUTHORITY_COMMAND_DENIED": true, "AUTHORITY_MUTATION_OWNERSHIP_DENIED": true,
	"COMPUTER_PARTICIPANT_NOT_FOUND": true, "COMPUTER_APPROVAL_NOT_FOUND": true, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE": true,
	"COMPUTER_APPROVAL_STORE_UNAVAILABLE": true, "COMPUTER_PATH_INVALID": true, "COMPUTER_INVALID_REQUEST": true,
	"WORKSPACE_INVALID_REQUEST": true, "WORKSPACE_POLICY_TOO_LARGE": true, "WORKSPACE_REQUEST_CANCELLED": true,
	"WORKSPACE_PATH_REFUSED": true, "WORKSPACE_ROOT_CHANGED": true, "WORKSPACE_NOT_FOUND": true, "WORKSPACE_NOT_A_FILE": true,
	"WORKSPACE_FILE_TOO_LARGE": true, "WORKSPACE_RACE_DETECTED": true, "WORKSPACE_NOT_TEXT": true, "WORKSPACE_HELPER_FAILED": true,
}
var sources = map[string]bool{
	"computer-approval": true, "task-admission": true, "task-grant": true, "owner-restriction": true, "unverified-provenance": true,
	"role": true, "computer-policy": true, "native-host": true, "authority-store": true, "native-workspace": true, "contract": true,
}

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
		return "", failure(authority.Fail("COMPUTER_INVALID_REQUEST", "contract"))
	}
	out, err := c.app().AuthorizeReadDiagnostic(ctx, input)
	if err != nil {
		return "", failure(err)
	}
	if out == nil {
		return "", failure(nil)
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
		return nil, failure(err)
	}
	if out == nil {
		return nil, failure(nil)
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
		return nil, failure(err)
	}
	if out == nil {
		return nil, failure(nil)
	}
	return &ListResponse{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantID: out.ParticipantID, TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID,
		RelativePath: out.RelativePath, Entries: slices.Clone(out.Entries), Truncated: out.Truncated, Unshown: Unshown(out.Unshown)}, nil
}
