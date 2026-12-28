// Package route approves the one route by which coding tasks reach the owner's
// Codex, and forgets it. The owner names a folder, a project or a thread and a
// sandbox; everything else is measured or read here, and nothing is offered to
// the settings that was not proven in the same call. It starts no task and
// changes nothing of Codex.
package route

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// budget is for everything before the save: the desktop waits no longer than
// half a minute for one call.
const budget = 25 * time.Second

// Status is what became of the saved route.
type Status = task.RouteStatus

const (
	Done    = task.RouteDone
	Refused = task.RouteRefused
	Unknown = task.RouteUnknown
)

// Dependencies are a Service's ports.
type Dependencies struct {
	Settings    peer.RouteSettings
	Decoder     client.TaskCurrentSettingsDecoder
	Models      capability.TaskSourceModelResolver
	Folders     client.CodexFolders
	Probe       client.CodexProbe
	Connections client.CodexConnections
	// Home is the profile of the Codex that the owner works in. The socket is the
	// one that Codex keeps there.
	Home string
	Now  func() time.Time
	// WithTimeout is the context function of that name, injected because this
	// layer may not reach it.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service makes one approval at a time. The end of the route waits for none.
type Service struct {
	d    Dependencies
	lane chan struct{}
}

// New is inert.
func New(d Dependencies) *Service { return &Service{d: d, lane: make(chan struct{}, 1)} }

// enter takes the lane without waiting for it; nil says that an approval is under
// way.
func (s *Service) enter() (leave func()) {
	select {
	case s.lane <- struct{}{}:
		return func() { <-s.lane }
	default:
		return nil
	}
}

// Outcome is what became of one change. Detail narrows some codes by another
// closed word. Unknown is never retried here: the route may be saved.
type Outcome struct {
	Status       Status
	Code, Detail string
}

func refused(code string) Outcome { return Outcome{Status: Refused, Code: code} }

// answered is what the owner of the settings said. No answer, or one that says
// nothing, says nothing about the file.
func answered(answer peer.RouteAnswer, err error) Outcome {
	switch {
	case err != nil:
	case answer.Status == Done, answer.Status == Refused:
		return Outcome{Status: answer.Status, Code: answer.Code}
	case answer.Status == Unknown && answer.Code != "":
		return Outcome{Status: Unknown, Code: answer.Code}
	}
	return Outcome{Status: Unknown, Code: codex.SettingsUnsaved}
}
