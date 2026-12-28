package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var pushing = invocation.Call[wire.ComputerDesktopFactsRequest, *computerv1.DesktopFactsResponse]{
	Request: "ComputerDesktopFactsRequest", Response: "ComputerDesktopFactsResponse", Ended: ended[wire.ComputerDesktopFactsRequest],
	Result: func(out *computerv1.DesktopFactsResponse) (any, error) {
		return wire.ComputerDesktopFactsResponse{Applied: out.GetApplied()}, nil
	},
}

// Push replaces the facts with the ones the desktop now measures.
func (s *Server) Push(ctx context.Context, in *computerv1.DesktopFactsRequest) (*computerv1.DesktopFactsResponse, error) {
	snapshot := app.Snapshot{Quit: in.GetQuit(), Update: in.GetUpdate(), Agent: in.GetAgent(),
		Configuring: in.GetConfiguring(), Fresh: in.GetFresh()}
	if told := in.GetResources(); told != nil {
		snapshot.Resources = &app.Resources{Executable: told.GetExecutable(), Directory: told.GetDirectory(), Pinned: told.GetPinned(),
			Digest: told.GetDigest(), Home: told.GetHome(), Temp: told.GetTemp(), Runtime: told.GetRuntime()}
		if carried := told.GetClient(); carried != nil {
			snapshot.Resources.Client = &client.TunnelExecutable{Path: carried.GetPath(), SHA256: carried.GetSha256()}
		}
	}
	pushed, err := s.owner.Push(ctx, app.PushCommand{Counter: in.GetCounter(), Snapshot: snapshot})
	if err != nil {
		return nil, err
	}
	return &computerv1.DesktopFactsResponse{Applied: pushed.Applied}, nil
}
