package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// tunnel configures, checks and starts the client, and records the runtime and
// its launch. A step that a withdrawal refused says nothing about the
// runtime.
func (a *attempt) tunnel(held connector.Settings, selected tunnel.Executable, reference string, opened capabilityport.Opened) capabilityport.ConnectionAnswer {
	s, deps := a.s, a.s.deps
	computer, generation := held.Computer.Generation, held.Connector.Generation
	runtime := connector.Attempt{
		ConnectorGeneration:  generation,
		ComputerGeneration:   computer,
		BuildID:              deps.BuildID,
		LaunchContractSHA256: opened.LaunchSHA256,
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	// Reading the resources has no effect and may read a whole app image: a
	// withdrawal ends it.
	told, err := deps.Desktop.Resources(a.ctx)
	if err != nil {
		return a.unreachable(runtime, "configure", domain.ErrConnectorConfigure)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	mcp := deps.MCP
	mcp.LaunchContract = opened.LaunchFile
	if err := deps.Tunnel.Configure(a.kept, clientport.TunnelConfiguration{
		Executable:          selected,
		TunnelID:            *held.Connector.TunnelID,
		CredentialReference: reference,
		MCP:                 mcp,
		Check:               question(a.permitted),
		Confirm:             question(a.permitted),
	}); err != nil {
		if failure.Of(err) == failure.Unknown {
			// The effect is unknown whether or not it can be recorded.
			runtime.Phase = "configure"
			a.record(connector.RuntimeUnknown, runtime.Generation(), computer)
			return a.unknown(domain.ErrConnectorUnknown)
		}
		// A refused step wrote nothing: it is recorded whatever refused it,
		// which withdraws the live proof.
		return a.unreachable(runtime, "configure", domain.ErrConnectorConfigure)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	// The doctor only reads: a withdrawal ends it.
	if err := deps.Tunnel.Doctor(a.ctx, clientport.TunnelDoctor{
		Executable: selected,
		Check:      question(a.permitted),
	}); err != nil {
		// The doctor only reads, so a lost answer of it leaves no effect to keep
		// as unknown: it is unreachable too.
		return a.unreachable(runtime, "doctor", domain.ErrConnectorDoctor)
	}
	// Nothing is launched once the drain of a Quit or a Stop began.
	if !a.permitted() {
		return a.withdrawn()
	}
	s.sending()
	// The tunnel may wait for an earlier client first: the resources are then
	// read again, and have to be where they were.
	recheck := func(context.Context) error {
		now, err := deps.Desktop.Resources(a.ctx)
		if err == nil && now != told {
			return errResourcesMoved
		}
		return err
	}
	started, err := deps.Tunnel.Start(a.kept, clientport.TunnelStart{
		Executable:           selected,
		ConnectorGeneration:  generation,
		ComputerGeneration:   computer,
		BuildID:              deps.BuildID,
		LaunchContractSHA256: opened.LaunchSHA256,
		// Confirm is the last question before the one attempt, so it hears a
		// cancellation and an expiry; Check is asked during the wait too.
		Check:   question(a.alive),
		Wait:    question(a.permitted),
		Recheck: recheck,
		Confirm: question(a.permitted),
	})
	a.sent = err == nil || failure.Of(err) == failure.Unknown
	return a.observeClient(runtime, started, err)
}
