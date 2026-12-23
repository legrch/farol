package audit

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

// What became of one entry of an append.
const (
	Kept    = "kept"
	Refused = "refused"
	Unknown = "unknown"
)

// Item is one entry a writer recorded and the workspace identifier its caller
// used, nil where the operation named none.
type Item struct {
	Entry     []byte
	Workspace *string
}

// AppendCommand is a writer's batch and, when they changed, its counters.
type AppendCommand struct {
	Writer   string
	Items    []Item
	Counters []byte
}

// AppendResult answers each item, and whether the counters were stored.
type AppendResult struct {
	Entries []string
	Saved   bool
}

// Append stores the entries that fit the schema, once. A failed write leaves
// every one of them unknown.
func (s *Service) Append(ctx context.Context, command AppendCommand) (*AppendResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	if len(command.Items) > audit.BatchEntries {
		return nil, ErrUnavailable
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	result := &AppendResult{Entries: make([]string, len(command.Items))}
	labels := s.current()
	var entries []audit.Entry
	var admitted []int
	for n, item := range command.Items {
		entry, ok := audit.Recorded(item.Entry, item.Workspace, labels)
		if !ok {
			result.Entries[n] = Refused
			continue
		}
		entries, admitted = append(entries, entry), append(admitted, n)
	}
	outcome := Kept
	if len(entries) > 0 {
		if s.Repository.Append(entries) != nil {
			outcome = Unknown
		}
		for _, n := range admitted {
			result.Entries[n] = outcome
		}
		s.prune()
	}
	result.Saved = s.keep(command.Writer, command.Counters)
	return result, nil
}

// Workspace is one approved workspace as its owner named it.
type Workspace struct{ ID, Label string }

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
			return nil, ErrUnavailable
		}
		labels := []audit.Label{}
		for _, each := range command.Workspaces {
			label, ok := audit.NewLabel(each.ID, each.Label)
			if !ok {
				return nil, ErrUnavailable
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

// FlushCommand is a writer's last counters.
type FlushCommand struct {
	Writer   string
	Counters []byte
}

// FlushResult reports whether the counters were stored.
type FlushResult struct{ Saved bool }

// Flush stores what is left of a writer. Every append is on disk when it is
// answered, so there is nothing else to wait for than the gate.
func (s *Service) Flush(ctx context.Context, command FlushCommand) (*FlushResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	return &FlushResult{Saved: s.keep(command.Writer, command.Counters)}, nil
}
