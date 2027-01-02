package tunnel

import (
	"context"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var probing = invocation.Call[wire.ComputerTunnelProbe, *computer.TunnelJob]{
	Response: "ComputerTunnelJob",
}

// Probe asks a file for its version and answers the job that does.
func (s *Server) Probe(ctx context.Context, in *computer.TunnelProbe) (*computer.TunnelJob, error) {
	at := in.GetHost()
	selection := tunnel.Selection{Path: in.GetExecutablePath()}
	if in.ExpectedPath != nil || in.ExpectedSha256 != nil {
		selection.Expected = &tunnel.Executable{
			Path:   in.GetExpectedPath(),
			SHA256: in.GetExpectedSha256(),
		}
	}
	probed, err := s.tunnels.ProbeTunnel(ctx, tunnelsvc.ProbeTunnelCommand{
		Host: tunnel.Host{
			Root: at.GetRoot(),
			Home: at.GetHome(),
			Temp: at.GetTemp(),
		},
		Selection: selection,
	})
	if err != nil {
		return nil, err
	}
	if probed.Refused != "" {
		return nil, refused(probed.Refused)
	}
	return &computer.TunnelJob{Job: probed.Job}, nil
}
