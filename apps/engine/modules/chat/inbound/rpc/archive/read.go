package archive

import (
	"context"
	"encoding/hex"

	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatArchiveReadRequest, *chatv1.ArchiveReply]{
	Response: "ChatArchiveReply",
	Ended:    func(*wire.ChatArchiveReadRequest) error { return archivesvc.Unavailable },
}

func (s *Server) Read(ctx context.Context, in *chatv1.ArchiveReadRequest) (*chatv1.ArchiveReply, error) {
	digest, ok := decodeDigest(in.GetDigest())
	if !ok {
		return nil, archivesvc.Invalid
	}
	reply, err := s.archives.ReadArchivedResult(ctx, archivesvc.ReadArchivedResultQuery{
		Key:    in.GetKey(),
		Digest: digest,
	})
	if err != nil {
		return nil, err
	}
	return &chatv1.ArchiveReply{
		Observation: reply.Observation,
		Summary:     summary(reply.Summary),
		Text:        reply.Text,
	}, nil
}

// decodeDigest accepts only the canonical lowercase hex of exactly 32 bytes.
func decodeDigest(value string) ([32]byte, bool) {
	var digest [32]byte
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != len(digest) || hex.EncodeToString(raw) != value {
		return digest, false
	}
	copy(digest[:], raw)
	return digest, true
}
