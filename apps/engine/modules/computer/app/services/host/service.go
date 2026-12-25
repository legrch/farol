// Package host is the one owner, in memory, of what only the desktop knows:
// whether it admits anything, whether an Agent or a configuration request is
// under way, which tasks and edits are under way, and what a start needs of the
// running app. The desktop pushes the whole of its part with a counter, and
// enters and leaves each task and edit. The Go owners ask here instead of
// asking the desktop.
//
// Until the first push every question is answered as the careful one. All of
// it ends with this process, as the desktop's own admissions end with theirs.
//
// Lock order: mu is a leaf. It guards memory alone and is held over no port
// call, so that it may be asked under any other lock, the settings turn
// included, and never waits behind an effect.
package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Snapshot is the whole of what the desktop pushes.
type Snapshot struct {
	// Quit: Quit has closed admission. It never opens again.
	Quit bool
	// Update: an installed update has closed admission. One that is called off
	// opens it again.
	Update bool
	// Agent: a native Agent is working.
	Agent bool
	// Configuring: a configuration request is being served.
	Configuring bool
	// Fresh: this session never owned a tunnel an earlier run left.
	Fresh bool
	// Fence is what the launch recovery of the execution fence left, nil where
	// it could keep no record.
	Fence *connector.FenceRecovery
	// Resources names what the tunnel client runs, nil where none is told.
	Resources *Resources
}

// Dependencies are the owners around the facts.
type Dependencies struct {
	// Image rechecks an app that runs from a private copy of the installed
	// image; nil where this process has no such owner, and then nothing is run
	// from one.
	Image capability.InstalledImage
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Service is the one owner of the desktop's facts.
type Service struct {
	deps Dependencies
	// mu guards the rest.
	mu gate
	// pushed: a first push was taken. counter is that of the newest one.
	pushed  bool
	counter uint64
	held    Snapshot
	// quit stays once any push said so.
	quit bool
	// entries are the tasks and edits under way, by the desktop's operation.
	entries map[string]Kind
	// quiet counts the drains and updates that hold every task and edit off.
	quiet int
	// work counts what only an update waits for, and updates the updates among
	// the quiets, which hold that off too.
	work, updates int
}

// New composes the owner. Nothing is known until the first push.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, mu: make(gate, 1), entries: map[string]Kind{}}
}

// PushCommand is one push of the desktop's part.
type PushCommand struct {
	// Counter orders the pushes of one desktop.
	Counter  uint64
	Snapshot Snapshot
}

// PushResult says whether the push was taken: one that is not newer than the
// newest changes nothing.
type PushResult struct{ Applied bool }

// Push takes the desktop's part as it now is.
func (s *Service) Push(_ context.Context, command PushCommand) (*PushResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.pushed && command.Counter <= s.counter {
		return &PushResult{}, nil
	}
	s.pushed, s.counter = true, command.Counter
	s.held = command.Snapshot
	s.held.Fence, s.held.Resources = clone(command.Snapshot.Fence), command.Snapshot.Resources.clone()
	s.quit = s.quit || command.Snapshot.Quit
	return &PushResult{Applied: true}, nil
}

func clone[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// closed reports that nothing is admitted. The caller holds mu.
func (s *Service) closed() bool { return !s.pushed || s.quit || s.held.Update }

// AgentCommand records whether an Agent runs as its admission ends.
type AgentCommand struct{ Running bool }

// AgentResult is its answer.
type AgentResult struct{}

// Agent records what the release of an Agent admission said. The authority's
// owner calls it before it frees the reservation; the desktop pushes the end of
// the Agent after that release was answered.
func (s *Service) Agent(_ context.Context, command AgentCommand) (*AgentResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.held.Agent = command.Running
	return &AgentResult{}, nil
}

// FactsQuery asks what is known now.
type FactsQuery struct{}

// FactsResult is the desktop's admissions at one moment.
type FactsResult struct {
	// Quit is a Closed that never ends.
	Closed, Quit, Agent, Configuring bool
	// Editing and Task: a workspace edit, or a ChatGPT or Codex host task, is
	// entered.
	Editing, Task, Fresh bool
	Fence                *connector.FenceRecovery
	// Told is what the desktop named of the running app, not checked: whoever
	// runs something of it asks Resources.
	Told *Resources
}

// Facts answers from memory.
func (s *Service) Facts(context.Context, FactsQuery) (*FactsResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if !s.pushed {
		return &FactsResult{Closed: true, Agent: true, Configuring: true, Editing: true, Task: true}, nil
	}
	result := &FactsResult{
		Closed: s.closed(), Quit: s.quit, Agent: s.held.Agent, Configuring: s.held.Configuring,
		Fresh: s.held.Fresh, Fence: clone(s.held.Fence), Told: s.held.Resources.clone(),
	}
	for _, kind := range s.entries {
		if kind == Edit {
			result.Editing = true
		} else {
			result.Task = true
		}
	}
	return result, nil
}
