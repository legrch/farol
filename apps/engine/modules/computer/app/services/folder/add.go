package folder

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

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
	Revision    uint64
}

// Add measures the folder again before it approves it.
func (s *Service) Add(ctx context.Context, command AddCommand) (*AddResult, error) {
	refuse := func(code string) (*AddResult, error) { return &AddResult{Outcome: refused(code)}, nil }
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
	newID := s.deps.NewID()
	recorded := s.deps.Records.Add(kept, settings.AddCommand{
		WorkspaceID: newID, Root: picked.Root, Label: label, Home: s.deps.Home, Access: access,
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
	id := state.Computer.Workspaces[at].WorkspaceID
	// A second pick of an approved folder adds nothing, and what an earlier
	// addition left over is not its own.
	s.mu.lock()
	s.addedID, s.addedGeneration = "", state.Computer.Generation
	if id == newID {
		s.addedID = id
	}
	s.mu.unlock()
	return &AddResult{Outcome: done(), WorkspaceID: id, Revision: state.Revision}, nil
}
