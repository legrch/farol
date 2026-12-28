package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var probing = invocation.Call[wire.ComputerTunnelProbe, *computerv1.TunnelJob]{
	Request: "ComputerTunnelProbe", Response: "ComputerTunnelJob", Ended: ended[wire.ComputerTunnelProbe],
}

// Probe asks a file for its version and answers the job that does.
func (s *Server) Probe(ctx context.Context, in *computerv1.TunnelProbe) (*computerv1.TunnelJob, error) {
	at := in.GetHost()
	selection := client.TunnelSelection{Path: in.GetExecutablePath()}
	if in.ExpectedPath != nil || in.ExpectedSha256 != nil {
		selection.Expected = &client.TunnelExecutable{Path: in.GetExpectedPath(), SHA256: in.GetExpectedSha256()}
	}
	probed, err := s.owner.Probe(ctx, service.ProbeCommand{
		Host: service.Host{Root: at.GetRoot(), Home: at.GetHome(), Temp: at.GetTemp()}, Selection: selection})
	if err != nil {
		return nil, err
	}
	if probed.Refused != "" {
		return nil, refused(probed.Refused)
	}
	return &computerv1.TunnelJob{Job: probed.Job}, nil
}
