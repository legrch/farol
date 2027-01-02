package handoff

import (
	"context"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ListHandoffsQuery asks for up to Limit rows after Cursor. Zero is the maximum.
type ListHandoffsQuery struct {
	Limit  int
	Cursor string
}

// ListHandoffsResult has the Cursor of the next page in Next, empty on the last one.
type ListHandoffsResult struct {
	Rows []Row
	Next string
}

// ListHandoffs reads the journal and asks no provider.
func (s *Service) ListHandoffs(ctx context.Context, q ListHandoffsQuery) (*ListHandoffsResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*ListHandoffsResult, error) {
		if q.Limit < 0 || q.Limit > maxRows || q.Cursor != "" && !task.ID(q.Cursor) {
			return nil, domain.ErrInvalid
		}
		if err := asked(ctx, one.by.Caller); err != nil {
			return nil, err
		}
		// No row is asked about for an empty journal, and nothing is told all the
		// same to a participant that is not bound.
		if one.by.Project == nil {
			return nil, domain.ErrUnavailable
		}
		limit := q.Limit
		if limit == 0 {
			limit = maxRows
		}
		stored, err := one.Journal.List(ctx)
		if err != nil {
			return nil, domain.ErrUnknown
		}
		out := &ListHandoffsResult{Rows: []Row{}}
		// readers has the grant of each binding asked, nil where its rows are left
		// out, and told those whose rows the answer speaks of.
		readers := map[task.Binding]*capabilityport.HandoffGrant{}
		var told []*capabilityport.HandoffGrant
		for _, found := range stored {
			t := found.Snapshot.Task
			if t.ID() <= q.Cursor || !one.own(t.Binding(), t.Parent(), t.Admission().Binding) {
				continue
			}
			reader, known := readers[t.Binding()]
			if !known {
				if reader, err = one.listing(ctx, t.Binding()); err != nil {
					return nil, err
				}
				readers[t.Binding()] = reader
			}
			if reader == nil {
				continue
			}
			// The row that only says there is a next page is told of too.
			if !slices.Contains(told, reader) {
				told = append(told, reader)
			}
			if len(out.Rows) == limit {
				out.Next = out.Rows[limit-1].TaskID
				break
			}
			out.Rows = append(out.Rows, row(found))
		}
		// Without a row there is no grant to disclose, and the caller is still asked.
		if len(told) == 0 {
			if err := one.by.Caller(ctx); err != nil {
				return nil, err
			}
		}
		for _, reader := range told {
			if err := one.discloseJournal(ctx, reader); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

const maxRows = 50

// listing is the reading grant of a listed binding, nil where its rows are left
// out.
func (c call) listing(ctx context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	reader, err := c.Access.Reading(ctx, capabilityport.ReadingParams{
		Party:   c.by,
		Binding: binding,
	})
	switch {
	case task.RowAlone(err):
		return nil, nil
	case err != nil:
		return nil, domain.ErrUnavailable
	}
	return reader, nil
}

// discloseJournal ends a list, for one of the grants whose rows it speaks of. A
// grant that is lost by then withholds the whole list, whatever refused it.
func (c call) discloseJournal(ctx context.Context, reader *capabilityport.HandoffGrant) error {
	if c.Access.Reread(ctx, capabilityport.RereadParams{
		Party:  c.by,
		Reader: reader,
	}) != nil {
		return domain.ErrUnavailable
	}
	return c.by.Caller(ctx)
}
