package connector

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// SelectApp saves the owner's ChatGPT app choice. Choosing another app ends the
// confirmation, which carries no app identity.
func SelectApp(settings Settings, selection AppSelection) (Delta, error) {
	connector := settings.Connector
	if settings.Connect.OutcomeUnknown || connector.runtimeUnknown() {
		return Delta{}, domain.ErrConnectorAppUnknown
	}
	if connector.TunnelID == nil || *connector.TunnelID != selection.TunnelID ||
		connector.Generation != selection.ConnectorGeneration {
		return Delta{}, domain.ErrConnectorAppChanged
	}
	next := settings
	next.Revision++
	next.Connector.ChatGPTApp = &selection
	if previous := connector.ChatGPTApp; previous == nil || previous.Name != selection.Name {
		if previous != nil {
			next.Connector.Confirmation = nil
		}
		next.Connect = pendingReadiness(settings.Connect, connector, "Check the selected app in ChatGPT.")
	}
	return Apply(settings, next, false)
}

// RestartedApp is the choice a ready restart carries into its new generation,
// nil when there is nothing to save. The choice only routes a check.
func RestartedApp(settings Settings) *AppSelection {
	connector := settings.Connector
	selected, runtime := connector.ChatGPTApp, connector.Runtime
	if selected == nil || connector.TunnelID == nil || selected.TunnelID != *connector.TunnelID ||
		// The generation it already has needs no write; a later one is not ours.
		selected.ConnectorGeneration >= connector.Generation ||
		settings.Connect.OutcomeUnknown ||
		runtime == nil || runtime.State != RuntimeReady ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.ComputerGeneration != settings.Computer.Generation {
		return nil
	}
	carried := *selected
	carried.ConnectorGeneration = connector.Generation
	return &carried
}

// SelectedApp is the ChatGPT app the owner chose for the current tunnel and
// connector generation. It routes a check and proves nothing.
func (c Connector) SelectedApp() (string, bool) {
	selected := c.ChatGPTApp
	if selected == nil || c.TunnelID == nil || selected.TunnelID != *c.TunnelID || selected.ConnectorGeneration != c.Generation {
		return "", false
	}
	return selected.Name, true
}

// ValidDigest reports a SHA-256 in lowercase hexadecimal.
func ValidDigest(value string) bool {
	return digest.Valid(value)
}
