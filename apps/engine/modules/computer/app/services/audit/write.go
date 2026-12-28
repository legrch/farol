package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// What became of one entry of an append.
const (
	Kept    = "kept"
	Refused = "refused"
	Unknown = "unknown"
)

// Item is one event a writer recorded and the workspace identifier its caller
// used, nil where the operation named none.
type Item struct {
	Event     []byte
	Workspace *string
}

// AppendCommand is a writer's batch and, when they changed, its counters.
type AppendCommand struct {
	Writer   string
	Items    []Item
	Counters []byte
	// GivenUp reports that the writer was answered that this batch is stalled,
	// so that it counts the batch itself; a writer that was not then gets its
	// answer. Asked once, after every wait. Nil where it cannot happen.
	GivenUp func() bool
}

// AppendResult answers each item, and whether the counters were stored.
type AppendResult struct {
	Entries []string
	Saved   bool
}

// Append makes the row of each event and stores those that fit the schema, once.
// A failed write leaves every one of them unknown. What a row could not be, or
// could not be kept as, is counted here, for the writer that handed it in only
// said what happened.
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
	var counted audit.Counters
	var entries []audit.Entry
	var admitted []int
	var uncertain int64
	for n, item := range command.Items {
		event, ok := audit.Observed(item.Event, item.Workspace, labels, s.Repository.NewID())
		if event.Unmapped {
			counted.UnmappedCodes++
		}
		if !ok {
			result.Entries[n] = Refused
			counted.Add(audit.Unfit(event))
			continue
		}
		if event.Uncertain {
			uncertain++
		}
		entries, admitted = append(entries, event.Row), append(admitted, n)
	}
	outcome := Kept
	if len(entries) > 0 {
		if s.add(entries) != nil {
			outcome = Unknown
			counted.WriteFailures++
			counted.DroppedEntries += int64(len(entries))
			counted.UnrecordedUncertainEntries += uncertain
		}
		for _, n := range admitted {
			result.Entries[n] = outcome
		}
		s.prune()
	}
	result.Saved = s.keep(command.Writer, command.Counters)
	s.publish()
	if command.GivenUp == nil {
		s.count(counted)
		return result, nil
	}
	// One batch has one counter. Asked here, under the Gate and after every wait
	// for the disk that the batch makes: a writer that was given up on counts
	// what this batch lost, and only it cannot see a code the log has no place
	// for. Nothing waits after the question, so the count stays owed to the disk
	// until the next turn of the log's work, or the end of the backend.
	if command.GivenUp() {
		counted = audit.Counters{UnmappedCodes: counted.UnmappedCodes}
	}
	s.owe(counted)
	return result, nil
}

// owe adds to the log's own counters, which the next publish stores.
func (s *Service) owe(counted audit.Counters) {
	if !counted.Empty() {
		s.own.Add(counted)
		s.unsaved = true
	}
}

// count adds to the log's own counters and publishes them.
func (s *Service) count(counted audit.Counters) {
	if counted.Empty() {
		return
	}
	s.owe(counted)
	s.publish()
}

// lost counts rows that never reached the log, and stores every count that is
// still owed: a backend that closes has no later turn for it.
func (s *Service) lost(counted audit.Counters) {
	if s.open() != nil {
		return
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	s.owe(counted)
	s.publish()
}

// publish stores the log's own counters where they are owed, and reports that
// none are. Every later turn of the log's work asks again, so that a loss the
// disk would not take for a moment is still there after a restart.
func (s *Service) publish() bool {
	if s.unsaved && s.Repository.SaveCounters(s.Repository.Writer(), s.own) == nil {
		s.unsaved = false
	}
	return !s.unsaved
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
	// Both are tried: the writer's counts and the log's own, which may be owed.
	kept := s.keep(command.Writer, command.Counters)
	published := s.publish()
	return &FlushResult{Saved: kept && published}, nil
}
