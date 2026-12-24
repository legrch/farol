package custody

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/settings"
)

// The owner settles the fence it set whenever it KNOWS the outcome. A
// settlement that itself failed is kept here, in this process only, and retried
// by the next key change; a restart forgets it. It is bound to the exact fenced
// document (generation and the revision the begin step published): any other
// write moves the revision, after which the owner can no longer prove it owns
// the fence. An unknown key file outcome retains nothing and stays fenced,
// since nothing in memory can prove what the disk holds. A fence that nobody
// retains is taken over only by a new key that names it: see adopt.
type retained struct {
	generation, revision uint64
	// complete settles a stored key; otherwise the fence is only released.
	complete         bool
	digest, tunnelID string
}

// Recovery names the fenced document this owner can still settle. TunnelID is
// the tunnel the stored key was written for, which a retry must repeat; it is
// nil where the recovery only releases the fence.
type Recovery struct {
	Generation, Revision uint64
	TunnelID             *string
}

func (r *retained) recovery() *Recovery {
	if r == nil {
		return nil
	}
	out := &Recovery{Generation: r.generation, Revision: r.revision}
	if r.complete {
		tunnel := r.tunnelID
		out.TunnelID = &tunnel
	}
	return out
}

func (r *Recovery) same(other *Recovery) bool {
	if r == nil || other == nil {
		return r == other
	}
	if r.Generation != other.Generation || r.Revision != other.Revision || (r.TunnelID == nil) != (other.TunnelID == nil) {
		return false
	}
	return r.TunnelID == nil || *r.TunnelID == *other.TunnelID
}

func (s *Service) retain(next *retained) {
	s.mu.lock()
	defer s.mu.unlock()
	s.retained = next
}

// owned is the retained settlement while the document still is the one it was
// made over; one that is not is dropped here. A completion also needs a known
// runtime.
func (s *Service) owned(ctx context.Context) *retained {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.retained
	if held == nil {
		return nil
	}
	if current := s.deps.Records.Current(ctx); current != nil {
		record, err := settings.Held(current)
		if err == nil && record.Connect.OutcomeUnknown && record.Connector.Generation == held.generation &&
			record.Revision == held.revision && (!held.complete || !runtimeUnknown(record)) {
			return held
		}
	}
	s.retained = nil
	return nil
}

// standing is the fence of a key change in the document as it is, whoever set
// it; nil where there is none, or where it is not the only thing unknown.
func (s *Service) standing(ctx context.Context) *retained {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return nil
	}
	record, err := settings.Held(current)
	if err != nil || !record.CredentialFenced() {
		return nil
	}
	return &retained{generation: record.Connector.Generation, revision: record.Revision}
}

// RecoveryQuery asks what can still be settled.
type RecoveryQuery struct{}

// RecoveryResult is nil where nothing can.
type RecoveryResult struct{ Recovery *Recovery }

// Recovery answers without waiting for a command under way.
func (s *Service) Recovery(ctx context.Context, _ RecoveryQuery) (*RecoveryResult, error) {
	return &RecoveryResult{Recovery: s.owned(ctx).recovery()}, nil
}
