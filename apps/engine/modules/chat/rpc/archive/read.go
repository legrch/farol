package archive

import (
	"context"
	"encoding/hex"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatArchiveReadRequest, *chatv1.ArchiveReply]{
	Request: "ChatArchiveReadRequest", Response: "ChatArchiveReply",
	Ended: func(*wire.ChatArchiveReadRequest) error { return app.Unavailable },
	Result: func(out *chatv1.ArchiveReply) (any, error) {
		return wire.ChatArchiveReply{Observation: out.GetObservation(), Summary: summaryResult(out.GetSummary()), Text: out.GetText()}, nil
	},
}

func (s *Server) Read(ctx context.Context, in *chatv1.ArchiveReadRequest) (*chatv1.ArchiveReply, error) {
	digest, ok := decodeDigest(in.GetDigest())
	if !ok {
		return nil, app.Invalid
	}
	reply, err := s.archive.Read(ctx, app.ReadQuery{Key: in.GetKey(), Digest: digest})
	if err != nil {
		return nil, err
	}
	return &chatv1.ArchiveReply{Observation: reply.Observation, Summary: summary(reply.Summary), Text: reply.Text}, nil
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
