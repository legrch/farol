package folder

import (
	"context"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// PickAnswer is what the native folder picker answered.
type PickAnswer string

const (
	PickChosen    PickAnswer = "chosen"
	PickCancelled PickAnswer = "cancelled"
	PickInvalid   PickAnswer = "invalid"
)

// Picked is what the desktop measured at the pick. Root is canonical; it, the
// label and the identity are set where the answer is chosen.
type Picked struct {
	Answer      PickAnswer
	Root, Label string
	Identity    authority.RootIdentity
}

// refusal is why a pick names no folder, empty when it does.
func (p *Picked) refusal() string {
	switch {
	case p != nil && p.Answer == PickCancelled:
		return rules.CodeCancelled
	case p == nil || p.Answer != PickChosen || !authority.CanonicalPath(p.Root) || !rules.Measured(p.Identity):
		return rules.CodeSelection
	}
	return ""
}

// pick is the one pending pick.
type pick struct {
	id     string
	picked Picked
	until  time.Time
}

// DiscardCommand ends the pending pick before the desktop opens its picker.
type DiscardCommand struct{ Facts Facts }

// DiscardResult is its answer.
type DiscardResult struct{ Outcome }

// Discard refuses while an Agent holds the approval, and then nothing changes.
func (s *Service) Discard(_ context.Context, command DiscardCommand) (*DiscardResult, error) {
	if command.Facts.Agent {
		return &DiscardResult{refused(rules.CodeAgent)}, nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = nil
	return &DiscardResult{done()}, nil
}

// PickCommand keeps what the picker answered, with the facts as they are now.
type PickCommand struct {
	Facts  Facts
	Picked Picked
}

// PickResult names the pending pick.
type PickResult struct {
	Outcome
	SelectionID, DisplayPath string
}

// Pick keeps the one pending pick, for one use within its lifetime.
func (s *Service) Pick(_ context.Context, command PickCommand) (*PickResult, error) {
	if code := command.Picked.refusal(); code != "" {
		return &PickResult{Outcome: refused(code)}, nil
	}
	if command.Facts.Closed {
		return &PickResult{Outcome: refused(rules.CodeAuthority)}, nil
	}
	if command.Facts.Agent {
		return &PickResult{Outcome: refused(rules.CodeAgent)}, nil
	}
	id := s.deps.NewID()
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = &pick{id: id, picked: command.Picked, until: s.deps.Now().Add(rules.PickLifetime)}
	return &PickResult{Outcome: done(), SelectionID: id, DisplayPath: command.Picked.Root}, nil
}

// AddCommand approves the picked folder: the pending pick of SelectionID, or,
// without one, what the desktop picked just now.
type AddCommand struct {
	Facts       Facts
	SelectionID string
	Picked      *Picked
	// Access is read where it is empty.
	Access authority.Access
}

// AddResult names the approved folder, also one that was approved before.
type AddResult struct {
	Outcome
	WorkspaceID string
}

// take consumes the pending pick, whatever the asked one is.
func (s *Service) take(id string) *Picked {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.picked
	s.picked = nil
	if held == nil || held.id != id || rules.Expired(held.until, s.deps.Now()) {
		return nil
	}
	return &held.picked
}

// Add measures the folder again before it approves it.
func (s *Service) Add(ctx context.Context, command AddCommand) (*AddResult, error) {
	refuse := func(code string) (*AddResult, error) { return &AddResult{Outcome: refused(code)}, nil }
	if command.Facts.Agent {
		return refuse(rules.CodeAgent)
	}
	picked := command.Picked
	if command.SelectionID != "" {
		picked = s.take(command.SelectionID)
	}
	if code := picked.refusal(); code != "" {
		return refuse(code)
	}
	waiting, stop := s.readBound(ctx)
	defer stop()
	if measured, err := s.identity(ctx, waiting, picked.Root); err != nil || measured != picked.Identity {
		return refuse(rules.CodeRootChanged)
	}
	access := command.Access
	if access == "" {
		access = authority.ReadAccess
	}
	label, valid := rules.Label(picked.Label)
	if access != authority.ReadAccess && access != authority.WriteAccess || !valid {
		return refuse(rules.CodeInput)
	}
	identity := picked.Identity
	kept, cancel := s.kept(ctx)
	defer cancel()
	recorded := s.deps.Records.Add(kept, settings.AddCommand{
		WorkspaceID: s.deps.NewID(), Root: picked.Root, Label: label, Home: s.deps.Home, Access: access,
		RootIdentity: &identity,
	})
	if recorded.Status != Done || recorded.Document == nil {
		return &AddResult{Outcome: passed(recorded)}, nil
	}
	// The folder is named by its root: a folder approved before changes nothing
	// in the document, so no difference would name it.
	state, err := settings.Read(recorded.Document)
	if err != nil {
		return &AddResult{Outcome: Outcome{Status: Done, Code: rules.CodeSelection}}, nil
	}
	at := slices.IndexFunc(state.Computer.Workspaces, func(w snapshot.Workspace) bool { return w.Root == picked.Root })
	if at < 0 {
		return &AddResult{Outcome: Outcome{Status: Done, Code: rules.CodeSelection}}, nil
	}
	return &AddResult{Outcome: done(), WorkspaceID: state.Computer.Workspaces[at].WorkspaceID}, nil
}
