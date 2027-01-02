package folder

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Add approves the picked folder: the pending pick of the asked selection, or,
// without one, what the desktop picked just now. It measures the folder again
// before it approves it, and names the approved folder, also one that was
// approved before. Access is read where it is empty.
func (s *Capability) Add(ctx context.Context, _ folder.Facts, asked authority.Addition) (capabilityport.AuthorityAdded, error) {
	refuse := func(code string) (capabilityport.AuthorityAdded, error) {
		return addition(connector.Declined(code)), nil
	}
	var picked *folder.Picked
	if held := asked.Picked; held != nil {
		picked = &folder.Picked{
			Answer:   folder.PickAnswer(held.Answer),
			Root:     held.Root,
			Label:    held.Label,
			Identity: held.Identity,
		}
	}
	if asked.SelectionID != "" {
		picked = s.take(asked.SelectionID)
	}
	if code := picked.Refusal(); code != "" {
		return refuse(code)
	}
	waiting, stop := s.readBound(ctx)
	defer stop()
	if measured, err := s.identity(ctx, waiting, picked.Root); err != nil || measured != picked.Identity {
		return refuse(folder.CodeRootChanged)
	}
	access, allowed := folder.PickAccess(asked.Access)
	label, valid := folder.Label(picked.Label)
	if !allowed || !valid {
		return refuse(folder.CodeInput)
	}
	identity := picked.Identity
	kept, cancel := s.kept(ctx)
	defer cancel()
	newID := s.deps.NewID()
	recorded := s.deps.Records.Record(kept, request.Added(settings.AddCommand{
		WorkspaceID:  newID,
		Root:         picked.Root,
		Label:        label,
		Home:         s.deps.Home,
		Access:       access,
		RootIdentity: &identity,
	}))
	if recorded.Status != connector.RecordDone || recorded.Document == nil {
		return addition(recorded.Outcome()), nil
	}
	// The folder is named by its root: a folder approved before changes nothing
	// in the document, so no difference would name it.
	state, err := settings.Read(recorded.Document)
	saved := state.AtRoot(picked.Root)
	if err != nil || saved == nil {
		return addition(connector.Outcome{
			Status: connector.RecordDone,
			Code:   folder.CodeSelection,
		}), nil
	}
	id := saved.WorkspaceID
	// A second pick of an approved folder adds nothing, and what an earlier
	// addition left over is not its own.
	s.mu.Lock()
	s.addedID, s.addedGeneration = "", state.Computer.Generation
	if id == newID {
		s.addedID = id
	}
	s.mu.Unlock()
	out := addition(connector.Succeeded())
	out.WorkspaceID, out.Revision = id, state.Revision
	return out, nil
}

// addition is an outcome that names no folder.
func addition(outcome connector.Outcome) capabilityport.AuthorityAdded {
	return capabilityport.AuthorityAdded{Recorded: connector.Recorded{
		Status: outcome.Status,
		Code:   outcome.Code,
	}}
}

// take consumes the pending pick, whatever the asked one is.
func (s *Capability) take(id string) *folder.Picked {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.picked
	s.picked = nil
	if held == nil || held.id != id || folder.Expired(held.until, s.deps.Now()) {
		return nil
	}
	return &held.picked
}
