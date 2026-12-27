package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RouteStatus is what became of a change of the saved Task route. The zero value
// is no answer.
type RouteStatus uint8

const (
	RouteDone RouteStatus = iota + 1
	// RouteRefused: nothing was saved.
	RouteRefused
	// RouteUnknown: it may be saved. It is never retried.
	RouteUnknown
)

// RouteAnswer is that, with the code of a refusal or of what is unknown.
type RouteAnswer struct {
	Status RouteStatus
	Code   string
}

// RouteFacts are the saved facts that one approval is made over, and their
// revision.
type RouteFacts struct {
	Revision uint64
	Settings []byte
}

// Route is one approved route in full.
type Route struct {
	Transport, SocketPath, ExpectedCodexHome string
	WorkspaceID, ProjectID                   string
	ThreadID, TurnID                         string
	// Project and Writer share one Git common directory.
	Project, Writer                    task.Root
	Sandbox, ApprovalPolicy            string
	ComputerGeneration, HostGeneration uint64
	ApprovedAtMillis, ExpiresAtMillis  int64
}

// RouteSettings is the owner of the saved route, reached through its published
// contract.
type RouteSettings interface {
	// Facts are the settings as they are saved now; an error says they cannot be
	// shown.
	Facts(context.Context) (RouteFacts, error)
	// Admits is the code that would refuse an approval now, empty where none does.
	Admits(context.Context) (string, error)
	Record(ctx context.Context, route Route, revision uint64) (RouteAnswer, error)
	Clear(context.Context) (RouteAnswer, error)
}
