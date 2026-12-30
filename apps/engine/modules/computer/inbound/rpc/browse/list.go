package browse

import (
	"context"
	"encoding/json"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.ComputerSettingsListRequest, *computerv1.SettingsListResponse]{
	Request: "ComputerSettingsListRequest", Response: "ComputerSettingsListResponse", Ended: ended[wire.ComputerSettingsListRequest],
}

// ListSettings names what one folder holds. The answer names the publication it
// was asked under, which is the one it was read under.
func (s *Server) ListSettings(ctx context.Context, in *computerv1.SettingsListRequest) (*computerv1.SettingsListResponse, error) {
	out, err := s.folders.List(ctx, service.SettingsListQuery{Publication: publication(in.GetPublication()),
		ListQuery: service.ListQuery{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()}})
	if err != nil {
		return nil, err
	}
	// An empty folder is an empty array.
	entries, err := json.Marshal(append([]string{}, out.Entries...))
	if err != nil {
		return nil, err
	}
	return &computerv1.SettingsListResponse{Publication: in.GetPublication(), WorkspaceId: text(out.WorkspaceID), RelativePath: text(out.RelativePath),
		Root: root(out.Root, out.RootIdentity), Entries: entries, Truncated: out.Truncated}, nil
}
