package folder

import (
	"context"
	"encoding/json"
	"strings"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// The wire carries the entries as raw JSON, so the answer does not spell itself.
var listing = invocation.Call[wire.FolderListRequest, *computerv1.FolderListAnswer]{
	Request: "FolderListRequest", Response: "FolderListAnswer", Ended: ended[wire.FolderListRequest],
	Result: func(out *computerv1.FolderListAnswer) (any, error) {
		entries, err := json.Marshal(append([]string{}, out.GetEntries()...))
		if err != nil {
			return nil, err
		}
		return wire.FolderListAnswer{Status: out.GetStatus(), Code: out.Code, Entries: entries, Truncated: out.GetTruncated()}, nil
	},
}

// List names what one folder holds.
func (s *Server) List(ctx context.Context, in *computerv1.FolderListRequest) (*computerv1.FolderListAnswer, error) {
	result, err := s.folders.List(ctx, service.ListQuery{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()})
	if err != nil {
		return nil, err
	}
	out := &computerv1.FolderListAnswer{Status: statuses[result.Status], Code: optional(result.Code), Truncated: result.Truncated}
	for _, entry := range result.Entries {
		out.Entries = append(out.Entries, strings.ToValidUTF8(entry, "\uFFFD"))
	}
	return out, nil
}
