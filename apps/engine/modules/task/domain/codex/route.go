package codex

import (
	"slices"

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

// Failures of the saved host and its shared proxy.
const (
	HostNotConfigured    = "CODEX_HOST_NOT_CONFIGURED"
	RouteRefused         = "CODEX_TASK_ROUTE_REFUSED"
	RouteUnavailable     = "CODEX_TASK_ROUTE_UNAVAILABLE"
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

// ProjectCatalogue identifies an invalid project listing.
const ProjectCatalogue = "project_catalogue"

// RefuseRoute names the check that refused a project.
func RefuseRoute(check string) *domain.CodexFailure {
	return &domain.CodexFailure{
		Code:   RouteRefused,
		Detail: check,
	}
}

// ControlSocket is where the Codex of that home listens for its proxies.
func ControlSocket(home string) string {
	return home + "/app-server-control/app-server-control.sock"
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
