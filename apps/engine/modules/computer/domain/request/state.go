package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// facts is what the rules read of one revision of the settings. Field names
// are the ones the file stores.
type facts struct {
	Revision uint64 `json:"revision"`
	Computer struct {
		ComputerID string               `json:"computerId"`
		Generation uint64               `json:"generation"`
		Name       string               `json:"name"`
		Commands   authority.Commands   `json:"commands"`
		FilePolicy authority.FilePolicy `json:"filePolicy"`
		Workspaces []folder             `json:"workspaces"`
	} `json:"computer"`
	// Step is the Computer setup step, which alone holds the folder's
	// verification, and Connect the connector's.
	Step      computerStep    `json:"step"`
	Connector connectorRecord `json:"connector"`
	Connect   readiness       `json:"connect"`
}

type computerStep struct {
	readiness
	Verified *snapshot.Verification `json:"verified"`
}

type identity struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

type metadata struct {
	GitDirectory    string `json:"gitDirectory"`
	CommonDirectory string `json:"commonDirectory"`
}

type check struct {
	CheckID            string   `json:"checkId,omitempty"`
	BuildID            string   `json:"buildId"`
	ComputerGeneration uint64   `json:"computerGeneration"`
	VerifiedAt         string   `json:"verifiedAt"`
	RootIdentity       identity `json:"rootIdentity"`
	WritableByOthers   bool     `json:"writableByOthers,omitempty"`
}

type folder struct {
	WorkspaceID        string           `json:"workspaceId"`
	Root               string           `json:"root"`
	Label              string           `json:"label"`
	Access             authority.Access `json:"access"`
	ExcludedPaths      []string         `json:"excludedPaths"`
	RootIdentity       *identity        `json:"rootIdentity,omitempty"`
	GitMetadata        *metadata        `json:"gitMetadata,omitempty"`
	GitHistoryApproved *bool            `json:"gitHistoryApproved,omitempty"`
	AccessCheck        *check           `json:"accessCheck"`
}

// The connector record as the file stores it. Its selection, app and observation
// are also what a command gives the rules.
type clientSelection struct {
	ExecutablePath   string `json:"executablePath"`
	ExecutableSHA256 string `json:"executableSha256"`
	Version          string `json:"version"`
	Protocol         string `json:"protocol"`
}

type tunnelClient struct {
	clientSelection
	VerifiedAt string `json:"verifiedAt"`
}

type appSelection struct {
	Name                string `json:"name"`
	TunnelID            string `json:"tunnelId"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
}

type observation struct {
	State              connector.RuntimeState `json:"state"`
	RuntimeGeneration  string                 `json:"runtimeGeneration"`
	ComputerGeneration uint64                 `json:"computerGeneration"`
	BuildID            string                 `json:"buildId"`
}

type savedRuntime struct {
	observation
	ConnectorGeneration uint64 `json:"connectorGeneration"`
	ObservedAt          string `json:"observedAt"`
}

type confirmation struct {
	TunnelID            string `json:"tunnelId"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
	ConfirmedAt         string `json:"confirmedAt"`
}

type connectorRecord struct {
	Generation   uint64               `json:"generation"`
	Profile      string               `json:"profile"`
	TunnelID     *string              `json:"tunnelId"`
	TunnelClient *tunnelClient        `json:"tunnelClient"`
	Credential   connector.Credential `json:"credential"`
	ChatGPTApp   *appSelection        `json:"chatgptApp,omitempty"`
	Runtime      *savedRuntime        `json:"runtime"`
	Confirmation *confirmation        `json:"confirmed"`
}

type readiness struct {
	Visited        bool                  `json:"visited"`
	Skipped        bool                  `json:"skipped"`
	Configured     bool                  `json:"configured"`
	Reachable      snapshot.Reachability `json:"reachable"`
	NeedsAction    *string               `json:"needsAction"`
	Unavailable    *string               `json:"unavailable"`
	OutcomeUnknown bool                  `json:"outcomeUnknown"`
	Recovery       string                `json:"recovery,omitempty"`
}

func (c connectorRecord) value() connector.Connector {
	out := connector.Connector{
		Generation:   c.Generation,
		Profile:      c.Profile,
		TunnelID:     c.TunnelID,
		Credential:   c.Credential,
		ChatGPTApp:   (*connector.AppSelection)(c.ChatGPTApp),
		Confirmation: (*connector.Confirmation)(c.Confirmation),
	}
	if client := c.TunnelClient; client != nil {
		out.TunnelClient = &connector.TunnelClient{
			ClientSelection: connector.ClientSelection(client.clientSelection),
			VerifiedAt:      client.VerifiedAt,
		}
	}
	if runtime := c.Runtime; runtime != nil {
		out.Runtime = &connector.Runtime{
			RuntimeObservation:  connector.RuntimeObservation(runtime.observation),
			ConnectorGeneration: runtime.ConnectorGeneration,
			ObservedAt:          runtime.ObservedAt,
		}
	}
	return out
}

func (i identity) value() authority.RootIdentity {
	return authority.RootIdentity{
		Device: i.Device,
		Inode:  i.Inode,
	}
}

func (c *check) value() *snapshot.AccessCheck {
	if c == nil {
		return nil
	}
	return &snapshot.AccessCheck{
		CheckID:            c.CheckID,
		ComputerGeneration: c.ComputerGeneration,
		BuildID:            c.BuildID,
		VerifiedAt:         c.VerifiedAt,
		RootIdentity:       c.RootIdentity.value(),
		WritableByOthers:   c.WritableByOthers,
	}
}

// saved is the part the settings rules read and change.
func (f facts) saved() settings.State {
	c := f.Computer
	computer := snapshot.Computer{
		ComputerID: c.ComputerID,
		Generation: c.Generation,
		Name:       c.Name,
		Commands:   c.Commands,
		FilePolicy: c.FilePolicy,
	}
	for _, w := range c.Workspaces {
		out := snapshot.Workspace{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Label:              w.Label,
			Access:             w.Access,
			ExcludedPaths:      append([]string{}, w.ExcludedPaths...),
			GitHistoryApproved: w.GitHistoryApproved,
			AccessCheck:        w.AccessCheck.value(),
		}
		if w.RootIdentity != nil {
			out.RootIdentity = new(w.RootIdentity.value())
		}
		if w.GitMetadata != nil {
			out.GitMetadata = new(authority.GitMetadata(*w.GitMetadata))
		}
		computer.Workspaces = append(computer.Workspaces, out)
	}
	return settings.State{
		Revision: f.Revision,
		Computer: computer,
		Step: snapshot.Readiness{
			Configured:     f.Step.Configured,
			Reachable:      f.Step.Reachable,
			Verified:       f.Step.Verified,
			NeedsAction:    f.Step.NeedsAction,
			Unavailable:    f.Step.Unavailable,
			OutcomeUnknown: f.Step.OutcomeUnknown,
		},
	}
}

// record is the part the connector rules read and change.
func (f facts) record() connector.Settings {
	computer := connector.Computer{
		Generation:   f.Computer.Generation,
		Verification: f.Step.Verified,
	}
	for _, w := range f.Computer.Workspaces {
		out := connector.Workspace{WorkspaceID: w.WorkspaceID}
		if w.RootIdentity != nil {
			out.RootIdentity = new(connector.RootIdentity(*w.RootIdentity))
		}
		if c := w.AccessCheck; c != nil {
			out.AccessCheck = &connector.AccessCheck{
				BuildID:            c.BuildID,
				ComputerGeneration: c.ComputerGeneration,
				VerifiedAt:         c.VerifiedAt,
				RootIdentity:       connector.RootIdentity(c.RootIdentity),
			}
		}
		computer.Workspaces = append(computer.Workspaces, out)
	}
	return connector.Settings{
		Revision:  f.Revision,
		Computer:  computer,
		Connector: f.Connector.value(),
		Connect:   connector.Readiness(f.Connect),
	}
}
