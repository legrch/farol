//go:build unix

package tunnel

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

type Factory struct{}

// Build makes the tunnel owner of the host the desktop named, with this
// executable as the group's anchor.
func (Factory) Build(params clientport.BuildParams) (clientport.Tunnel, error) {
	host := params.Host
	var report func(tunnel.Report)
	if params.Observer != nil {
		report = params.Observer.Report
	}
	self, err := Executable()
	if err != nil {
		return nil, err
	}
	owner, err := New(Config{
		Root:   host.Root,
		Home:   host.Home,
		Temp:   host.Temp,
		Anchor: []string{self, AnchorCommand},
		Report: report,
	})
	if err != nil {
		return nil, err
	}
	return owner, nil
}
