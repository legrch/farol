package workspace

import (
	"context"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// workspaces is what this package asks of the workspace service.
type workspaces interface {
	AuthorizeReadDiagnostic(context.Context, workspacesvc.AuthorizeReadDiagnosticQuery) (*workspacesvc.AuthorizeReadDiagnosticResult, error)
	BootstrapWorkspace(context.Context, workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error)
	ListWorkspaces(context.Context, workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error)
	ListEntries(context.Context, workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error)
	ReadFile(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error)
	SearchFiles(context.Context, workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error)
}

// Calls serves the workspace service supplied by composition.
type Calls struct {
	service workspaces
}

// Serve binds the typed calls and diagnostic check to the same service.
func Serve(service workspaces) Calls {
	return Calls{service: service}
}

// identified is what every request of a method names about its caller.
type identified interface {
	GetOwnerId() string
	GetSessionId() string
	GetTaskId() string
	GetTaskEpoch() uint64
	GetParticipantId() string
	GetTurnId() string
}

// bindingOf is the binding a request expects of its lease.
func bindingOf(in identified) authority.Binding {
	return authority.Binding{
		Identity: authority.Identity{
			OwnerID:   in.GetOwnerId(),
			SessionID: in.GetSessionId(),
			TaskID:    in.GetTaskId(),
			TaskEpoch: in.GetTaskEpoch(),
		},
		ParticipantID: in.GetParticipantId(),
		TurnID:        in.GetTurnId(),
	}
}

// Typed are the calls composition opened on the module's typed contract. One it
// did not open is nil and is not offered.
type Typed struct {
	Read      func(Calls, wire.Context) envelope.Method
	List      func(Calls, wire.Context) envelope.Method
	Search    func(Calls, wire.Context) envelope.Method
	Catalogue func(Calls, wire.Context) envelope.Method
	Bootstrap func(Calls, wire.Context) envelope.Method
}

// Methods registers only opened calls. A socket shares its reads while
// the host pipe runs one at a time.
func (c Calls) Methods(peer wire.Context, typed Typed, shared bool) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	if typed.Read != nil {
		methods["computer.workspace.read"] = typed.Read(c, peer)
	}
	if typed.List != nil {
		methods["computer.workspace.list"] = typed.List(c, peer)
	}
	if typed.Search != nil {
		methods["computer.workspace.search"] = typed.Search(c, peer)
	}
	if typed.Catalogue != nil {
		methods["computer.workspace.catalogue"] = typed.Catalogue(c, peer)
	}
	if typed.Bootstrap != nil {
		methods["computer.workspace.bootstrap"] = typed.Bootstrap(c, peer)
	}
	for name, method := range methods {
		method.Shared = shared
		methods[name] = method
	}
	return methods
}
