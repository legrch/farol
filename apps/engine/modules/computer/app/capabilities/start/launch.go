package start

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func (a *attempt) startClient(intent connector.StartIntent) capabilityport.ConnectionAnswer {
	s, deps := a.s, a.s.deps
	if !a.permitted() {
		return a.withdrawn()
	}
	held, _, shown := s.held(a.kept)
	if !shown {
		return a.end(codeUnavailable)
	}
	if err := connector.AdmitLaunch(held); err != nil {
		return a.end(domain.ConnectorRefusal(err.Error()))
	}
	// The old owner is stopped above. The shipped client replaces a saved one
	// that differs without replaying anything.
	saved := held.Connector.TunnelClient
	var shipped *tunnel.Executable
	if deps.Shipped != nil {
		shipped = deps.Shipped.Facts().Shipped()
	}
	if shipped != nil && (saved.ExecutablePath != shipped.Path || saved.ExecutableSHA256 != shipped.SHA256) {
		if answer, bound := a.rebind(*shipped); !bound {
			return answer
		}
		if !a.permitted() {
			return a.withdrawn()
		}
		if held, _, shown = s.held(a.kept); !shown || held.Connector.TunnelClient == nil {
			return a.end(codeUnavailable)
		}
	}
	if held.Connector.TunnelClient == nil || held.Connector.TunnelID == nil {
		return a.end(domain.ErrConnectorConfigure)
	}
	return a.launch(held, intent)
}

// rebind probes the shipped client and saves it as the choice.
func (a *attempt) rebind(shipped tunnel.Executable) (capabilityport.ConnectionAnswer, bool) {
	deps := a.s.deps
	// The probe only asks the client what it is: a withdrawal ends it.
	probed, err := deps.Tunnel.Probe(a.ctx, tunnel.Selection{
		Path:     shipped.Path,
		Expected: &shipped,
	})
	if err != nil {
		if !a.permitted() {
			return a.withdrawn(), false
		}
		switch refusal := code(err); refusal {
		case string(domain.ErrConnectorClientStale), "TUNNEL_CLIENT_SELECTION_INVALID",
			string(domain.ErrConnectorClientUnsafe), "TUNNEL_CLIENT_INCOMPATIBLE":
			return a.end(domain.ConnectorRefusal(refusal)), false
		}
		return a.end("TUNNEL_CLIENT_PROBE_FAILED"), false
	}
	if deps.Tunnel.State().Running {
		return a.end(codeStopRequired), false
	}
	if !a.permitted() {
		return a.withdrawn(), false
	}
	recorded := a.note(deps.Records.Record(a.kept, request.Client(connector.ClientSelection{
		ExecutablePath:   probed.Executable.Path,
		ExecutableSHA256: probed.Executable.SHA256,
		Version:          probed.Version,
		Protocol:         "openai-tunnel-client/v1",
	}, deps.Now())))
	if recorded.Status != connector.RecordDone {
		return a.failed(recorded), false
	}
	return capabilityport.ConnectionAnswer{}, true
}

// launch verifies the selection, names the key and opens the session.
func (a *attempt) launch(held connector.Settings, intent connector.StartIntent) capabilityport.ConnectionAnswer {
	deps := a.s.deps
	selected := tunnel.Executable{
		Path:   held.Connector.TunnelClient.ExecutablePath,
		SHA256: held.Connector.TunnelClient.ExecutableSHA256,
	}
	// Settings pin the bytes, not only the path.
	if err := deps.Tunnel.Verify(a.kept, selected); err != nil {
		refusal := connector.ClassifyStart(connector.StartFault{
			Stage: connector.StageVerify,
			Code:  code(err),
		}).Refusal
		if intent.Resumes() {
			if !a.permitted() {
				return a.withdrawn()
			}
			recorded := a.note(deps.Records.Record(a.kept, request.Stopped(connector.Stop{
				Refusal: refusal,
				Purpose: connector.StopRequested,
			}, deps.Now())))
			if recorded.Status != connector.RecordDone {
				return a.failed(recorded)
			}
		}
		return a.end(refusal)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	reference, err := deps.Keys.Reference(a.kept)
	if err != nil || reference == nil {
		fault := connector.StartFault{Stage: connector.StageCredential}
		if err == nil {
			fault.Code = "CONNECTOR_CREDENTIAL_MISSING"
		}
		outcome := connector.ClassifyStart(fault)
		if outcome.Credential == connector.CredentialMissing {
			if !a.permitted() {
				return a.withdrawn()
			}
			// The start is refused whether or not the absence can be noted.
			a.note(deps.Records.Record(a.kept, request.Credential(connector.CredentialMissing)))
		}
		return a.end(outcome.Refusal)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	return a.open(held, selected, *reference)
}
