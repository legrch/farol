package settings

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The connector record and what a connector rule answers, with the names the
// file stores. The exported ones are also what a command of a connector rule is
// given and what the facts of a revision are read as.
type (
	SavedSelection struct {
		ExecutablePath   string `json:"executablePath"`
		ExecutableSHA256 string `json:"executableSha256"`
		Version          string `json:"version"`
		Protocol         string `json:"protocol"`
	}
	savedClient struct {
		SavedSelection
		VerifiedAt string `json:"verifiedAt"`
	}
	SavedApp struct {
		Name                string `json:"name"`
		TunnelID            string `json:"tunnelId"`
		ConnectorGeneration uint64 `json:"connectorGeneration"`
	}
	SavedObservation struct {
		State              connector.RuntimeState `json:"state"`
		RuntimeGeneration  string                 `json:"runtimeGeneration"`
		ComputerGeneration uint64                 `json:"computerGeneration"`
		BuildID            string                 `json:"buildId"`
	}
	savedRuntime struct {
		SavedObservation
		ConnectorGeneration uint64 `json:"connectorGeneration"`
		ObservedAt          string `json:"observedAt"`
	}
	savedConfirmation struct {
		TunnelID            string `json:"tunnelId"`
		ConnectorGeneration uint64 `json:"connectorGeneration"`
		ConfirmedAt         string `json:"confirmedAt"`
	}
	SavedConnector struct {
		Generation   uint64               `json:"generation"`
		Profile      string               `json:"profile"`
		TunnelID     *string              `json:"tunnelId"`
		TunnelClient *savedClient         `json:"tunnelClient"`
		Credential   connector.Credential `json:"credential"`
		ChatGPTApp   *SavedApp            `json:"chatgptApp,omitempty"`
		Runtime      *savedRuntime        `json:"runtime"`
		Confirmation *savedConfirmation   `json:"confirmed"`
	}
	SavedReadiness struct {
		Visited        bool                  `json:"visited"`
		Skipped        bool                  `json:"skipped"`
		Configured     bool                  `json:"configured"`
		Reachable      snapshot.Reachability `json:"reachable"`
		NeedsAction    *string               `json:"needsAction"`
		Unavailable    *string               `json:"unavailable"`
		OutcomeUnknown bool                  `json:"outcomeUnknown"`
		Recovery       string                `json:"recovery,omitempty"`
	}
	savedAccess struct {
		BuildID            string       `json:"buildId"`
		ComputerGeneration uint64       `json:"computerGeneration"`
		VerifiedAt         string       `json:"verifiedAt"`
		RootIdentity       rootIdentity `json:"rootIdentity"`
	}
	savedWorkspace struct {
		WorkspaceID  string        `json:"workspaceId"`
		RootIdentity *rootIdentity `json:"rootIdentity,omitempty"`
		AccessCheck  *savedAccess  `json:"accessCheck,omitempty"`
	}
	savedComputer struct {
		Generation   uint64                 `json:"generation"`
		Workspaces   []savedWorkspace       `json:"workspaces"`
		Verification *snapshot.Verification `json:"verified"`
	}
	savedSettings struct {
		Revision  uint64         `json:"revision"`
		Computer  savedComputer  `json:"computer"`
		Connector SavedConnector `json:"connector"`
		Connect   SavedReadiness `json:"connect"`
	}
	// writtenConnector holds the connector fields that change. A nil field keeps
	// the saved value.
	writtenConnector struct {
		Generation   *uint64                     `json:"generation,omitempty"`
		TunnelID     *renewed[string]            `json:"tunnelId,omitempty"`
		TunnelClient *renewed[savedClient]       `json:"tunnelClient,omitempty"`
		Credential   *connector.Credential       `json:"credential,omitempty"`
		ChatGPTApp   *renewed[SavedApp]          `json:"chatgptApp,omitempty"`
		Runtime      *renewed[savedRuntime]      `json:"runtime,omitempty"`
		Confirmation *renewed[savedConfirmation] `json:"confirmed,omitempty"`
	}
	writtenDelta struct {
		Revision  *uint64           `json:"revision,omitempty"`
		Connector *writtenConnector `json:"connector,omitempty"`
		Connect   *SavedReadiness   `json:"connect,omitempty"`
	}
)

// renewed is the new value of a field that may be empty: the value itself, null
// when the field is cleared. The writer removes a field the file omits when
// empty.
type renewed[T any] struct {
	value *T
}

// MarshalJSON writes the new value.
func (r renewed[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(r.value)
}

func renew[T, S any](next *connector.Next[T], spell func(T) S) *renewed[S] {
	if next == nil {
		return nil
	}
	out := &renewed[S]{}
	if next.Value != nil {
		out.value = new(spell(*next.Value))
	}
	return out
}

// SpellRecord writes the answer of a connector rule with the file's field names:
// an absent name is unchanged and null is cleared.
func SpellRecord(delta connector.Delta) any {
	out := writtenDelta{
		Revision: delta.Revision,
		Connect:  (*SavedReadiness)(delta.Connect),
	}
	if c := delta.Connector; c != nil {
		out.Connector = &writtenConnector{
			Generation:   c.Generation,
			TunnelID:     renew(c.TunnelID, func(id string) string { return id }),
			TunnelClient: renew(c.TunnelClient, spellClient),
			Credential:   c.Credential,
			ChatGPTApp:   renew(c.ChatGPTApp, func(a connector.AppSelection) SavedApp { return SavedApp(a) }),
			Runtime:      renew(c.Runtime, spellRuntime),
			Confirmation: renew(c.Confirmation, func(h connector.Confirmation) savedConfirmation { return savedConfirmation(h) }),
		}
	}
	return out
}

func spellClient(client connector.TunnelClient) savedClient {
	return savedClient{
		SavedSelection: SavedSelection(client.ClientSelection),
		VerifiedAt:     client.VerifiedAt,
	}
}

func spellRuntime(runtime connector.Runtime) savedRuntime {
	return savedRuntime{
		SavedObservation:    SavedObservation(runtime.RuntimeObservation),
		ConnectorGeneration: runtime.ConnectorGeneration,
		ObservedAt:          runtime.ObservedAt,
	}
}

func (s savedSettings) value() connector.Settings {
	return connector.Settings{
		Revision:  s.Revision,
		Computer:  s.Computer.value(),
		Connector: s.Connector.Value(),
		Connect:   s.Connect.Value(),
	}
}

func (c savedComputer) value() connector.Computer {
	out := connector.Computer{
		Generation:   c.Generation,
		Verification: c.Verification,
	}
	// No folders and none saved are different values.
	if c.Workspaces != nil {
		out.Workspaces = make([]connector.Workspace, len(c.Workspaces))
	}
	for i, w := range c.Workspaces {
		out.Workspaces[i] = w.value()
	}
	return out
}

func (w savedWorkspace) value() connector.Workspace {
	out := connector.Workspace{
		WorkspaceID:  w.WorkspaceID,
		RootIdentity: (*connector.RootIdentity)(w.RootIdentity),
	}
	if check := w.AccessCheck; check != nil {
		out.AccessCheck = &connector.AccessCheck{
			BuildID:            check.BuildID,
			ComputerGeneration: check.ComputerGeneration,
			VerifiedAt:         check.VerifiedAt,
			RootIdentity:       connector.RootIdentity(check.RootIdentity),
		}
	}
	return out
}

// Value is the record as the connector rules read it.
func (c SavedConnector) Value() connector.Connector {
	out := connector.Connector{
		Generation:   c.Generation,
		Profile:      c.Profile,
		TunnelID:     c.TunnelID,
		Credential:   c.Credential,
		Confirmation: (*connector.Confirmation)(c.Confirmation),
	}
	if client := c.TunnelClient; client != nil {
		out.TunnelClient = &connector.TunnelClient{
			ClientSelection: client.SavedSelection.Value(),
			VerifiedAt:      client.VerifiedAt,
		}
	}
	if app := c.ChatGPTApp; app != nil {
		out.ChatGPTApp = new(app.Value())
	}
	if runtime := c.Runtime; runtime != nil {
		out.Runtime = &connector.Runtime{
			RuntimeObservation:  runtime.SavedObservation.Value(),
			ConnectorGeneration: runtime.ConnectorGeneration,
			ObservedAt:          runtime.ObservedAt,
		}
	}
	return out
}

// Value is the Connect step.
func (r SavedReadiness) Value() connector.Readiness {
	return connector.Readiness(r)
}

// Value is the chosen tunnel client.
func (s SavedSelection) Value() connector.ClientSelection {
	return connector.ClientSelection(s)
}

// Value is the chosen ChatGPT app.
func (a SavedApp) Value() connector.AppSelection {
	return connector.AppSelection(a)
}

// Value is what a start or probe saw.
func (o SavedObservation) Value() connector.RuntimeObservation {
	return connector.RuntimeObservation(o)
}
