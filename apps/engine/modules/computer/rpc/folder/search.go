package folder

import (
	"context"
	"strings"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var searching = invocation.Call[wire.FolderSearchRequest, *computerv1.FolderSearchAnswer]{
	Request: "FolderSearchRequest", Response: "FolderSearchAnswer", Ended: ended[wire.FolderSearchRequest],
}

// Search finds a text in the files of one folder.
func (s *Server) Search(ctx context.Context, in *computerv1.FolderSearchRequest) (*computerv1.FolderSearchAnswer, error) {
	result, err := s.folders.Search(ctx, service.SearchQuery{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath(), Pattern: in.GetPattern()})
	if err != nil {
		return nil, err
	}
	out := &computerv1.FolderSearchAnswer{Status: statuses[result.Status], Code: optional(result.Code),
		ResultLimited: result.ResultLimited, ScanLimited: result.ScanLimited}
	for _, match := range result.Matches {
		out.Matches = append(out.Matches, &computerv1.SearchMatch{Path: strings.ToValidUTF8(match.Path, "\uFFFD"), Line: match.Line,
			Text: strings.ToValidUTF8(match.Text, "\uFFFD"), Truncated: match.Truncated})
	}
	return out, nil
}
