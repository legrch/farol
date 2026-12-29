// Package route publishes what the Task module needs to approve a Task route: the
// saved facts it is approved over, and the two changes of the saved route. The
// settings and the admission of every change stay with the Computer; what a route
// has to prove before it is offered here is Task's.
package route

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ErrUnavailable reports that there are no settings to approve a route over.
var ErrUnavailable = errors.New("route: settings unavailable")

const (
	configure = "host.configure-codex-tasks"
	invalid   = "SETTINGS_INPUT_INVALID"
	unsaved   = "SETTINGS_WRITE_FAILED"
)

// Status is what became of a change. The zero value is no answer.
type Status uint8

const (
	// Done: it is saved.
	Done Status = iota + 1
	// Refused: nothing was saved.
	Refused
	// Unknown: it may be saved. It is never repeated.
	Unknown
)

// Facts are the settings that a route is approved over, as the Task module reads
// them, and their revision.
type Facts struct {
	Revision uint64
	Settings []byte
}

// Identity is one physical folder.
type Identity struct{ Device, Inode string }

// Request is one route in full. ThreadID and TurnID are empty where the owner
// follows a project alone.
type Request struct {
	// Revision is the one the route was approved over: a change since refuses it.
	Revision                                 uint64
	Transport, SocketPath, ExpectedCodexHome string
	WorkspaceID, ProjectID                   string
	ThreadID, TurnID                         string
	ProjectRoot                              string
	Project, Writer                          Identity
	GitCommonDirectory                       string
	Sandbox, ApprovalPolicy                  string
	ComputerGeneration, HostGeneration       uint64
	ApprovedAt, ExpiresAt                    time.Time
}

// Response is what became of a change.
type Response struct {
	Status Status
	Code   string
}

type reader interface {
	Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error)
}

type changes interface {
	Admit(context.Context, authority.AdmitQuery) (*authority.AdmitResult, error)
	RecordRoute(context.Context, authority.RecordRouteCommand) (*authority.RecordRouteResult, error)
	ClearRoute(context.Context, authority.ClearRouteCommand) (*authority.ClearRouteResult, error)
}

// Contract is the saved Task route.
type Contract struct {
	settings  reader
	authority changes
}

// New publishes the route of these two owners. Without either it refuses.
func New(owner reader, admits changes) *Contract {
	if owner == (*settings.Service)(nil) || admits == (*authority.Service)(nil) || owner == nil || admits == nil {
		return &Contract{}
	}
	return &Contract{settings: owner, authority: admits}
}

func (c *Contract) absent() bool { return c == nil || c.settings == nil }

// Facts are the settings as they are saved and served now. Settings that may not
// be the saved ones, or that grant what the owner took away, are none.
func (c *Contract) Facts(ctx context.Context) (Facts, error) {
	if c.absent() {
		return Facts{}, ErrUnavailable
	}
	shown, err := c.settings.Snapshot(ctx, settings.SnapshotQuery{})
	if err != nil || shown.Document == nil || shown.Unread || shown.Withheld {
		return Facts{}, ErrUnavailable
	}
	return Facts{Revision: shown.Document.Count("revision"), Settings: document.Compact(domain.TaskFacts(shown.Document))}, nil
}

// Admits is the code that would refuse an approval now, empty where none does. It
// only spares the owner long checks for nothing: Record is judged by itself.
func (c *Contract) Admits(ctx context.Context) (string, error) {
	if c.absent() {
		return "", ErrUnavailable
	}
	looked, err := c.authority.Admit(ctx, authority.AdmitQuery{Kind: configure})
	if err != nil {
		return "", err
	}
	return looked.Code, nil
}

// Record saves an approved route over exactly its revision.
func (c *Contract) Record(ctx context.Context, request Request) (Response, error) {
	if c.absent() {
		return Response{}, ErrUnavailable
	}
	made, err := c.authority.RecordRoute(ctx, authority.RecordRouteCommand{Route: request.approval()})
	if err != nil || made == nil {
		return Response{Status: Unknown, Code: unsaved}, nil
	}
	return answer(made.Status, made.Code), nil
}

// Clear forgets the route. Where there is none it is done, and it still moves the
// revision: an approval under way was made over the earlier one.
func (c *Contract) Clear(ctx context.Context) (Response, error) {
	if c.absent() {
		return Response{}, ErrUnavailable
	}
	made, err := c.authority.ClearRoute(ctx, authority.ClearRouteCommand{})
	if err != nil || made == nil {
		return Response{Status: Unknown, Code: unsaved}, nil
	}
	return answer(made.Status, made.Code), nil
}

func answer(status authority.Status, code string) Response {
	switch status {
	case authority.Done:
		return Response{Status: Done, Code: code}
	case authority.Refused:
		return Response{Status: Refused, Code: code}
	case authority.Unknown:
		return Response{Status: Unknown, Code: code}
	default:
		return Response{Status: Unknown, Code: unsaved}
	}
}

func (r Request) approval() domain.TaskRoute {
	return domain.TaskRoute{
		Revision: r.Revision, Transport: r.Transport, SocketPath: r.SocketPath, ExpectedCodexHome: r.ExpectedCodexHome,
		WorkspaceID: r.WorkspaceID, ProjectID: r.ProjectID, ThreadID: r.ThreadID, TurnID: r.TurnID, ProjectRoot: r.ProjectRoot,
		Project: domain.RouteIdentity(r.Project), Writer: domain.RouteIdentity(r.Writer), GitCommonDirectory: r.GitCommonDirectory,
		Sandbox: r.Sandbox, ApprovalPolicy: r.ApprovalPolicy, ComputerGeneration: r.ComputerGeneration, HostGeneration: r.HostGeneration,
		ApprovedAt: r.ApprovedAt, ExpiresAt: r.ExpiresAt,
	}
}
