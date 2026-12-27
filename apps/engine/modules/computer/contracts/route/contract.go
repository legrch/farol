// Package route publishes what the Task module needs to approve a Task route: the
// saved facts it is approved over, and the two changes of the saved route. The
// settings and the admission of every change stay with the Computer; what a route
// has to prove before it is offered here is Task's.
package route

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ErrUnavailable reports that there are no settings to approve a route over.
var ErrUnavailable = errors.New("route: settings unavailable")

const (
	configure = "host.configure-codex-tasks"
	forget    = "host.clear-codex-tasks"
	invalid   = "SETTINGS_INPUT_INVALID"
	unsaved   = "SETTINGS_WRITE_FAILED"
	instant   = "2006-01-02T15:04:05.000Z"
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

type writer interface {
	Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error)
	Route(context.Context, settings.RouteCommand) (*settings.RouteResult, error)
	Change(context.Context, settings.ChangeCommand) (*settings.ChangeResult, error)
	Announce(context.Context, settings.AnnounceCommand) (*settings.AnnounceResult, error)
	Retract(context.Context, settings.RetractCommand) (*settings.RetractResult, error)
}

type changes interface {
	Admit(context.Context, authority.AdmitQuery) (*authority.AdmitResult, error)
	Change(context.Context, authority.ChangeCommand) (*authority.ChangeResult, error)
}

// Contract is the saved Task route.
type Contract struct {
	settings  writer
	authority changes
}

// New publishes the route of these two owners. Without either it refuses.
func New(owner writer, admits changes) *Contract {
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
	route, err := document.Input("codexRoute", request.document())
	if err != nil {
		return Response{Status: Refused, Code: invalid}, nil
	}
	command := document.New(document.Pair{Key: "kind", Value: configure}, document.Pair{Key: "workspaceId", Value: request.WorkspaceID})
	return c.change(ctx, command, settings.Routed(route), func(ctx context.Context) (settings.Outcome, error) {
		saved, err := c.settings.Route(ctx, settings.RouteCommand{Route: route, Revision: &request.Revision, Now: request.ApprovedAt.UTC().Format(instant)})
		if err != nil {
			return settings.Outcome{}, err
		}
		return saved.Outcome, nil
	})
}

// Clear forgets the route. Where there is none it is done, and it still moves the
// revision: an approval under way was made over the earlier one.
func (c *Contract) Clear(ctx context.Context) (Response, error) {
	if c.absent() {
		return Response{}, ErrUnavailable
	}
	return c.change(ctx, document.New(document.Pair{Key: "kind", Value: forget}), domain.ClearRoute, func(ctx context.Context) (settings.Outcome, error) {
		saved, err := c.settings.Change(ctx, settings.ChangeCommand{Edit: domain.ClearRoute, Supersedes: true})
		if err != nil {
			return settings.Outcome{}, err
		}
		return saved.Outcome, nil
	})
}

// change is made as every change of the owner is: admitted by the owner of the
// authority, announced before anything is stopped for it, and marked as his.
func (c *Contract) change(ctx context.Context, command *document.Object, announced domain.Change, save func(context.Context) (settings.Outcome, error)) (Response, error) {
	made, err := c.authority.Change(ctx, authority.ChangeCommand{
		Command: command,
		Apply: func(ctx context.Context) (capability.Recorded, error) {
			saved, err := save(settings.ByOwner(ctx))
			if err != nil {
				return capability.Recorded{}, err
			}
			return capability.Recorded{Status: recorded[saved.Status], Code: saved.Code, Document: saved.Document}, nil
		},
		Announce: func(ctx context.Context) func(bool) string {
			ctx = settings.ByOwner(ctx)
			// What cannot be marked is said by the change, or by what takes it back.
			_, _ = c.settings.Announce(ctx, settings.AnnounceCommand{Change: announced})
			return func(refused bool) string {
				taken, err := c.settings.Retract(ctx, settings.RetractCommand{Unknown: !refused})
				if err != nil {
					return ""
				}
				return taken.Code
			}
		},
	})
	if err != nil {
		return Response{Status: Unknown, Code: unsaved}, nil
	}
	status, known := answered[made.Status]
	if !known {
		return Response{Status: Unknown, Code: unsaved}, nil
	}
	return Response{Status: status, Code: made.Code}, nil
}

var recorded = map[settings.Status]capability.RecordStatus{
	settings.Done: capability.RecordDone, settings.Refused: capability.RecordRefused, settings.Unknown: capability.RecordUnknown,
}

var answered = map[capability.RecordStatus]Status{
	capability.RecordDone: Done, capability.RecordRefused: Refused, capability.RecordUnknown: Unknown,
}

// document is the route as it is saved, its members in the order that every saved
// one has them.
func (r Request) document() *document.Object {
	identity := func(of Identity) *document.Object {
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
