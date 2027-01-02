package archive

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

type ReadArchivedResultQuery struct {
	Key    string
	Digest [32]byte
}
type ReadArchivedResultResult struct {
	Observation string
	Summary     Summary
	Text        string
}

func (s *Service) ReadArchivedResult(ctx context.Context, q ReadArchivedResultQuery) (*ReadArchivedResultResult, error) {
	if !digest.Valid(q.Key) || q.Digest == ([32]byte{}) {
		return nil, Invalid
	}
	lease, scope, err := s.admit(ctx)
	if err != nil {
		return nil, err
	}
	reply, err := s.deps.Store.ReadStoredReply(ctx, repoport.ArchiveReadSelection{
		ProfileID: scope.ProfileID,
		OwnerID:   scope.OwnerID,
		Key:       q.Key,
		Digest:    q.Digest,
	})
	if err != nil {
		return nil, Unavailable
	}
	if recheck(ctx, lease, scope) != nil {
		return nil, Refused
	}
	if reply == nil || !validSummary(reply.Summary) || reply.Summary.ProfileID != scope.ProfileID || reply.Summary.OwnerID != scope.OwnerID || reply.Summary.Key != q.Key || reply.Summary.Digest != q.Digest || !utf8.ValidString(reply.Text) || len(reply.Text) != reply.Summary.Bytes {
		return nil, Refused
	}
	out := &ReadArchivedResultResult{
		Observation: Observation,
		Summary:     summarize(reply.Summary),
		Text:        reply.Text,
	}
	if recheck(ctx, lease, scope) != nil {
		return nil, Refused
	}
	return out, nil
}
