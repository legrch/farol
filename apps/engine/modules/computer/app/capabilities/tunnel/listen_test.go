package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestTheOwnerBuiltReportsToWhoListens(t *testing.T) {
	var reported func(tunnel.Report)
	var taken []tunnel.Report
	c := New(Dependencies{Build: func(_ tunnel.Host, report func(tunnel.Report)) (client.Tunnel, error) {
		reported = report
		return &owner{}, nil
	}})
	c.Listen(func(report tunnel.Report) { taken = append(taken, report) })
	c.Use(at)
	reported(tunnel.Report{Event: "exit"})
	if len(taken) != 1 || taken[0].Event != "exit" {
		t.Fatal(taken)
	}
}
