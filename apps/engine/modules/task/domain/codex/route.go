package codex

import (
	"regexp"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Failures of the read-only checks before a task is admitted.
const (
	AccountChanged        = "CODEX_ACCOUNT_CHANGED"
	ConnectionUnavailable = "CODEX_CONNECTION_UNAVAILABLE"
	ModelsUnreadable      = "CODEX_MODELS_UNREADABLE"
	ProjectsUnreadable    = "CODEX_PROJECTS_UNREADABLE"
	SelectionChanged      = "CODEX_SELECTION_CHANGED"
)

// The codes of the approval of a Task route, as the desktop has always spelled
// them.
const (
	InputInvalid         = "SETTINGS_INPUT_INVALID"
	SettingsUnavailable  = "SETTINGS_UNAVAILABLE"
	SettingsUnsaved      = "SETTINGS_WRITE_FAILED"
	ChangeInProgress     = "AUTHORITY_CHANGE_IN_PROGRESS"
	HostNotConfigured    = "CODEX_HOST_NOT_CONFIGURED"
	HostRecheck          = "CODEX_HOST_RECHECK_REQUIRED"
	RouteRefused         = "CODEX_TASK_ROUTE_REFUSED"
	RouteUnavailable     = "CODEX_TASK_ROUTE_UNAVAILABLE"
	ObservationRefused   = "CODEX_TASK_OBSERVATION_REFUSED"
	SocketNotFound       = "CODEX_SHARED_SOCKET_NOT_FOUND"
	SocketAccessDenied   = "CODEX_SHARED_SOCKET_ACCESS_DENIED"
	SocketAlias          = "CODEX_SHARED_SOCKET_ALIAS_UNSUPPORTED"
	SocketInvalid        = "CODEX_SHARED_SOCKET_INVALID_TARGET"
	SocketUnchecked      = "CODEX_SHARED_SOCKET_CHECK_FAILED"
	ProxyLaunchFailed    = "CODEX_SHARED_PROXY_LAUNCH_FAILED"
	ProxyPipeFailed      = "CODEX_SHARED_PROXY_PIPE_FAILED"
	ProxyExited          = "CODEX_SHARED_PROXY_EXITED"
	ProxyTimeout         = "CODEX_SHARED_PROXY_TIMEOUT"
	ProxyInvalidIdentity = "CODEX_SHARED_PROXY_INVALID_IDENTITY"
	ProxyProtocolError   = "CODEX_SHARED_PROXY_PROTOCOL_ERROR"
	ProxyRPCError        = "CODEX_SHARED_PROXY_RPC_ERROR"
)

// What a refused route was refused by. A saved route also needs Git history.
const (
	ModelPolicy       = "model_policy"
	WorkspaceIdentity = "workspace_identity"
	ProjectRoot       = "project_root"
	GitIdentity       = "git_identity"
	ProjectCatalogue  = "project_catalogue"
	GitHistory        = "git_history"
)

const (
	// Transport names the one way a route reaches Codex.
	Transport = "codex-shared-proxy/v1"
	// ReadOnly and WorkspaceWrite are the sandboxes a route may have.
	ReadOnly       = "read-only"
	WorkspaceWrite = "workspace-write"
	// OnRequest is the approval policy of every route: Codex asks its own owner.
	OnRequest = "on-request"
	// RouteLifetime is how long an approval lasts. Nothing prolongs one.
	RouteLifetime = 12 * time.Hour
)

// RefuseRoute is the refusal of a route by one of its checks.
func RefuseRoute(check string) *domain.CodexFailure {
	return &domain.CodexFailure{Code: RouteRefused, Detail: check}
}

// ControlSocket is where the Codex of that home listens for its proxies.
func ControlSocket(home string) string {
	return home + "/app-server-control/app-server-control.sock"
}

// Choice is everything the owner says of a route: the folder, the project of
// Codex or the thread to follow, and the sandbox. A turn is one of that thread.
type Choice struct{ WorkspaceID, ProjectID, ThreadID, TurnID, Sandbox string }

var (
	threadID = regexp.MustCompile(`^(?:(?i:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
	turnID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,120}$`)
)

// Valid reports a choice that names a folder, a project or a thread, and a
// sandbox there is.
func (c Choice) Valid() bool {
	return uuid.V4(c.WorkspaceID) && (c.ProjectID != "" || c.ThreadID != "") &&
		(c.ProjectID == "" || uuid.V4(c.ProjectID)) &&
		(c.ThreadID == "" || threadID.MatchString(c.ThreadID)) &&
		(c.TurnID == "" || c.ThreadID != "" && turnID.MatchString(c.TurnID)) &&
		(c.Sandbox == ReadOnly || c.Sandbox == WorkspaceWrite)
}

// SavedProject reports a project identifier that a saved route may carry.
func SavedProject(id string) bool {
	return uuid.V4(id)
}

// Project is one project as Codex lists it.
type Project struct {
	ID    string
	Roots []string
}

// Addressable reports an ID that the client of a handed off task accepts.
func (p Project) Addressable() bool {
	return Identifier(p.ID)
}

// Thread is what a followed thread says about where it works.
type Thread struct{ ID, ProjectID, Directory string }

// RootsOf are the roots that Codex gives this project alone, once: a root of two
// projects belongs to neither, and one that is listed twice is refused by the
// client that would work over it. They are nil where the project is not listed.
func RootsOf(listed []Project, id string) []string {
	owners := map[string]int{}
	var own []string
	for _, project := range listed {
		for _, root := range project.Roots {
			owners[root]++
			if project.ID == id {
				own = append(own, root)
			}
		}
	}
	return slices.DeleteFunc(own, func(root string) bool { return owners[root] != 1 })
}
