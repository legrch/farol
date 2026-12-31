package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// AppendCommand is a writer's batch and, when they changed, its counters.
type AppendCommand struct {
	Writer   string
	Items    []audit.Item
	Counters []byte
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
func (w batchWriter) Append(ctx context.Context, command AppendCommand) (*AppendResult, error) {
	s := w.log
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	if len(command.Items) > audit.BatchEntries {
		return nil, errUnavailable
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
			result.Entries[n] = audit.AppendRefused
			counted.Add(audit.Unfit(event))
			continue
		}
		if event.Uncertain {
			uncertain++
		}
		entries, admitted = append(entries, event.Row), append(admitted, n)
	}
	outcome := audit.AppendKept
	if len(entries) > 0 {
		if s.add(entries) != nil {
			outcome = audit.AppendUnknown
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
	if w.givenUp == nil {
		s.count(counted)
		return result, nil
	}
	// One batch has one counter. Asked here, under the Gate and after every wait
	// for the disk that the batch makes: a writer that was given up on counts
	// what this batch lost, and only it cannot see a code the log has no place
	// for. Nothing waits after the question, so the count stays owed to the disk
	// until the next turn of the log's work, or the end of the backend.
	if w.givenUp() {
		counted = audit.Counters{UnmappedCodes: counted.UnmappedCodes}
	}
	s.owe(counted)
	return result, nil
}

// Append stores a batch whose writer waits for the answer.
func (s *Service) Append(ctx context.Context, command AppendCommand) (*AppendResult, error) {
	return s.writerFor(nil).Append(ctx, command)
}

// Append is that of the log. The work of a call that writes does not end with
// its caller, and goes on past an answer that was given up.
func (l *Lifetime) Append(ctx context.Context, command AppendCommand) (*AppendResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, givenUp func() bool) (*AppendResult, error) {
		return l.Log.writerFor(givenUp).Append(ctx, command)
	})
}

// batchWriter binds the abandonment check to a single batch. A nil check
// means the writer always waits for the answer.
type batchWriter struct {
	log     *Service
	givenUp func() bool
}

func (s *Service) writerFor(givenUp func() bool) batchWriter {
	return batchWriter{log: s, givenUp: givenUp}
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
