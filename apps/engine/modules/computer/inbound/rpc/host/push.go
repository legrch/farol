package host

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var pushing = invocation.Call[wire.ComputerDesktopFactsRequest, *computerv1.DesktopFactsResponse]{
	Request: "ComputerDesktopFactsRequest", Response: "ComputerDesktopFactsResponse", Ended: ended[wire.ComputerDesktopFactsRequest],
}

// Push replaces the facts with the ones the desktop now measures.
func (s *Server) Push(_ context.Context, in *computerv1.DesktopFactsRequest) (*computerv1.DesktopFactsResponse, error) {
	snapshot := domain.Snapshot{Quit: in.GetQuit(),
		Configuring: in.GetConfiguring(), Fresh: in.GetFresh()}
	if told := in.GetResources(); told != nil {
		snapshot.Resources = &domain.Resources{Executable: told.GetExecutable(), Directory: told.GetDirectory(),
			Home: told.GetHome(), Temp: told.GetTemp(), Runtime: told.GetRuntime()}
		if carried := told.GetClient(); carried != nil {
			snapshot.Resources.Client = &tunnel.Executable{Path: carried.GetPath(), SHA256: carried.GetSha256()}
		}
	}
	return &computerv1.DesktopFactsResponse{Applied: s.owner.Push(in.GetCounter(), snapshot)}, nil
}
