package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Join admits one process that serves a prepared contract, before it serves
// anything. It holds the shared lifetime until it leaves or dies.
func (s *Capability) Join(ctx context.Context, digest string) (capabilityport.LaunchMember, error) {
	if !lifecycle.Digest(digest) {
		return nil, domain.ErrLifecycleDigest
	}
	lock, err := s.files.LockLifetime(ctx, repoport.LockLifetimeParams{
		Exclusive: false,
		Wait:      0,
	})
	if err != nil {
		return nil, lifecycle.Refused(err)
	}
	marker, wrote, err := s.join(digest)
	if err != nil {
		return nil, released(outcome(err, wrote), lock)
	}
	return &member{
		turn:   make(chan struct{}, 1),
		marker: marker,
		lock:   lock,
	}, nil
}

func (s *Capability) join(digest string) (string, bool, error) {
	prepared, err := s.files.HasMarker(lifecycle.Prepared(digest))
	if err != nil {
		return "", false, err
	}
	if !prepared {
		return "", false, domain.ErrLifecyclePrepared
	}
	for _, name := range []string{lifecycle.Stopping, lifecycle.Revoked(digest)} {
		closed, err := s.files.HasMarker(name)
		if err != nil {
			return "", false, err
		}
		if closed {
			return "", false, domain.ErrLifecycleRevoked
		}
	}
	id, err := s.files.NewIdentity()
	if err != nil {
		return "", false, err
	}
	marker := lifecycle.Instance(id)
	created, err := s.files.CreateMarker(marker)
	return marker, created, err
}
