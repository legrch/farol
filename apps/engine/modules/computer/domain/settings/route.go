package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// RouteIdentity is one physical folder.
type RouteIdentity struct{ Device, Inode string }

// TaskRoute is one route in full. ThreadID and TurnID are empty where the owner
// follows a project alone.
type TaskRoute struct {
	// Revision is the one the route was approved over: a change since refuses it.
	Revision                                 uint64
	Transport, SocketPath, ExpectedCodexHome string
	WorkspaceID, ProjectID                   string
	ThreadID, TurnID                         string
	ProjectRoot                              string
	Project, Writer                          RouteIdentity
	GitCommonDirectory                       string
	Sandbox, ApprovalPolicy                  string
	ComputerGeneration, HostGeneration       uint64
	ApprovedAt, ExpiresAt                    time.Time
}

// Document is the route as it is saved, its members in the order that every saved
// one has them.
func (r TaskRoute) Document() *document.Object {
	identity := func(of RouteIdentity) *document.Object {
		return document.New(document.Pair{Key: "device", Value: of.Device}, document.Pair{Key: "inode", Value: of.Inode})
	}
	pairs := []document.Pair{
		{Key: "transport", Value: r.Transport}, {Key: "socketPath", Value: r.SocketPath}, {Key: "expectedCodexHome", Value: r.ExpectedCodexHome},
		{Key: "workspaceId", Value: r.WorkspaceID}, {Key: "projectId", Value: r.ProjectID},
	}
	if r.ThreadID != "" {
		pairs = append(pairs, document.Pair{Key: "observeThreadId", Value: r.ThreadID})
	}
	if r.TurnID != "" {
		pairs = append(pairs, document.Pair{Key: "observeTurnId", Value: r.TurnID})
	}
	return document.New(append(pairs,
		document.Pair{Key: "projectRoot", Value: r.ProjectRoot}, document.Pair{Key: "projectIdentity", Value: identity(r.Project)},
		document.Pair{Key: "writerIdentity", Value: identity(r.Writer)}, document.Pair{Key: "gitCommonDirectory", Value: r.GitCommonDirectory},
		document.Pair{Key: "execution", Value: document.New(document.Pair{Key: "sandbox", Value: r.Sandbox}, document.Pair{Key: "approvalPolicy", Value: r.ApprovalPolicy})},
		document.Pair{Key: "harness", Value: "codex"},
		document.Pair{Key: "computerGeneration", Value: float64(r.ComputerGeneration)}, document.Pair{Key: "hostGeneration", Value: float64(r.HostGeneration)},
		document.Pair{Key: "approvedAt", Value: r.ApprovedAt.UTC().Format(instant)}, document.Pair{Key: "expiresAt", Value: float64(r.ExpiresAt.UnixMilli())},
	)...)
}
