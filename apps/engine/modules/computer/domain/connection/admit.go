package connection

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const BindingChanged = "CONNECTOR_SETUP_BINDING_CHANGED"

// Admit checks the settings shown when the owner clicked Connect. Only the
// exact pending key change may enter over an uncertain record.
func Admit(origin *document.Object, binding connector.KeyBinding, tunnel string, key *connector.Secret, recovery *connector.KeyRecovery) (connector.Settings, domain.ConnectorRefusal) {
	if origin == nil || binding.Revision == 0 || binding.ComputerID == "" || origin.Text("computer.computerId") != binding.ComputerID {
		return connector.Settings{}, BindingChanged
	}
	held, err := settings.Held(origin)
	switch {
	case err != nil || held.Revision != binding.Revision || !connector.ValidTunnelID(tunnel),
		key != nil && !key.Valid(),
		key == nil && (recovery != nil || !sameTunnel(held, tunnel)):
		return connector.Settings{}, BindingChanged
	case held.Uncertain() && recovery == nil:
		return connector.Settings{}, domain.ErrConnectorUnknown
	case key == nil && held.Connector.Credential != connector.CredentialStored:
		return connector.Settings{}, domain.ErrConnectorCredential
	case recovery != nil && (!held.CredentialFenced() || recovery.Revision != binding.Revision || recovery.Generation != held.Connector.Generation):
		return connector.Settings{}, "CONNECTOR_RECOVERY_STALE"
	}
	return held, ""
}

func sameTunnel(held connector.Settings, tunnel string) bool {
	return held.Connector.TunnelID != nil && *held.Connector.TunnelID == tunnel
}

// KeySaved checks the publication before starting with a newly saved key.
func KeySaved(held connector.Settings, tunnel string) bool {
	return sameTunnel(held, tunnel) && held.Connector.Credential == connector.CredentialStored
}

// Follow accepts only the revision published by this command on the same
// Computer and folder generation.
func Follow(origin *document.Object, binding connector.KeyBinding, generation uint64) (connector.Settings, bool) {
	if origin == nil || origin.Count("revision") != binding.Revision || origin.Text("computer.computerId") != binding.ComputerID {
		return connector.Settings{}, false
	}
	next, err := settings.Held(origin)
	return next, err == nil && next.Computer.Generation == generation
}
