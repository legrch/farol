package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// LabelCommand tells the owner's workspaces where Set, and only asks for the
// current ones otherwise.
type LabelCommand struct {
	Set        bool
	Workspaces []Workspace
}

// LabelResult is the current index and whether a told one reached the disk.
type LabelResult struct {
	Workspaces []Workspace
	Saved      bool
}

// Label takes the owner's workspace names. The index is current from here on,
// whether or not the file could be replaced.
func (s *Service) Label(ctx context.Context, command LabelCommand) (*LabelResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	result := &LabelResult{Saved: true}
	if command.Set {
		if len(command.Workspaces) > audit.LabelCount {
			return nil, errUnavailable
		}
		labels := []audit.Label{}
		for _, each := range command.Workspaces {
			label, ok := audit.NewLabel(each.ID, each.Label)
			if !ok {
				return nil, errUnavailable
			}
			labels = append(labels, label)
		}
		s.labels, s.told = labels, true
		if s.Repository.SaveLabels(labels) != nil {
			result.Saved = false
		}
	}
	for _, label := range s.current() {
		result.Workspaces = append(result.Workspaces, Workspace{ID: label.WorkspaceID, Label: label.Label})
	}
	return result, nil
}

// Label is that of the log.
func (l *Lifetime) Label(ctx context.Context, command LabelCommand) (*LabelResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*LabelResult, error) { return l.Log.Label(ctx, command) })
}
