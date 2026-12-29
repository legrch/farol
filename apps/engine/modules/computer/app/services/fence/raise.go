package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type RaiseCommand struct{ Operation domain.Operation }

type RaiseResult struct{}

// Raise fences execution for one operation. An unknown outcome counts as
// raised. The wait for the right to raise ends with the caller's context, as
// nothing is written yet; from then on the work is finished whatever the caller
// does.
func (s *Service) Raise(ctx context.Context, cmd RaiseCommand) (*RaiseResult, error) {
	if err := s.raise(ctx, cmd.Operation); err != nil {
		return nil, err
	}
	return &RaiseResult{}, nil
}

func (s *Service) raise(ctx context.Context, operation domain.Operation) (err error) {
	mutation, err := s.files.Mutation(ctx, s.patience)
	if err != nil {
		return domain.Refused(err)
	}
	defer func() { err = released(err, mutation) }()
	ctx = context.WithoutCancel(ctx)
	record := domain.Record{Operation: operation, RaisedAt: s.now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if !record.Valid() {
		return domain.ErrRecord
	}
	lock, err := s.exclusive(ctx, domain.ErrActive)
	if err != nil {
		return err
	}
	defer func() { err = released(err, lock) }()
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.Refused(err)
	}
	for _, name := range names {
		if domain.Marked(name) {
			return domain.ErrShell
		}
	}
	return domain.Refused(s.files.Write(record))
}
