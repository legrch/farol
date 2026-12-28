package archive

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.ChatArchiveListRequest, *chatv1.ArchivePage]{
	Request: "ChatArchiveListRequest", Response: "ChatArchivePage",
	Ended: func(*wire.ChatArchiveListRequest) error { return app.Unavailable },
}

func (s *Server) List(ctx context.Context, in *chatv1.ArchiveListRequest) (*chatv1.ArchivePage, error) {
	page, err := s.archive.List(ctx, app.ListQuery{After: in.GetAfter()})
	if err != nil {
		return nil, err
	}
	out := &chatv1.ArchivePage{Observation: page.Observation, Next: page.Next, Unresolved: page.Unresolved}
	for _, entry := range page.Entries {
		out.Entries = append(out.Entries, summary(entry))
	}
	return out, nil
}
