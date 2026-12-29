package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type JoinCommand struct{ Digest string }

type JoinResult struct{ Member *Member }

// Join admits one process that serves a prepared contract, before it serves
// anything. It holds the shared lifetime until it leaves or dies.
func (s *Service) Join(ctx context.Context, cmd JoinCommand) (*JoinResult, error) {
	if !domain.Digest(cmd.Digest) {
		return nil, domain.ErrDigest
	}
	lock, err := s.files.Lock(ctx, false, 0)
	if err != nil {
		return nil, domain.Refused(err)
	}
	marker, wrote, err := s.join(cmd.Digest)
	if err != nil {
		return nil, released(outcome(err, wrote), lock)
	}
	return &JoinResult{Member: &Member{turn: make(chan struct{}, 1), marker: marker, lock: lock}}, nil
}

func (s *Service) join(digest string) (string, bool, error) {
	prepared, err := s.files.Marker(domain.Prepared(digest))
	if err != nil {
		return "", false, err
	}
	if !prepared {
		return "", false, domain.ErrPrepared
	}
	for _, name := range []string{domain.Stopping, domain.Revoked(digest)} {
		closed, err := s.files.Marker(name)
		if err != nil {
			return "", false, err
		}
		if closed {
			return "", false, domain.ErrRevoked
		}
	}
	id, err := s.files.Identity()
	if err != nil {
		return "", false, err
	}
	marker := domain.Instance(id)
	created, err := s.files.Mark(marker)
	return marker, created, err
}
