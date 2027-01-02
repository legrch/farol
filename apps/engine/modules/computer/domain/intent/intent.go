// Package intent holds the values of a read intent: one admitted preview of the
// Chat owner. Every value is comparable where the owner compares replays.
package intent

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Receipt is the admission receipt exactly as it was returned. It selects
// a captured preview only by comparison and never creates one.
type Receipt struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     string
	ParticipantID string
	TurnID        string
	Generation    string
	OperationID   string
	StoreRevision string
}

// Binding is the Chat identity of one preview and of its turns.
type Binding struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
	TaskID            string
	TaskEpoch         uint64
	ParticipantID     string
	TurnID            string
	OperationID       string
	TurnGeneration    uint64
}

// Computer is the Computer correlation of one turn of a preview.
func (b Binding) Computer(turn string) authority.Binding {
	return authority.Binding{
		Identity: authority.Identity{
			OwnerID:   b.OwnerID,
			SessionID: b.SessionID,
			TaskID:    b.TaskID,
			TaskEpoch: b.TaskEpoch,
		},
		ParticipantID: b.ParticipantID,
		TurnID:        turn,
	}
}

// Selection is one model selection.
type Selection struct {
	Provider         string
	Alias            string
	AccountID        string
	ModelID          string
	Effort           string
	Mode             string
	ToolsEnabled     bool
	ConnectorID      string
	ConnectorGrantID string
}

// Resolution records how a requested selection was resolved.
type Resolution struct {
	RequestedAlias    string
	RequestedExecutor string
	RequestedEffort   string
	RequestedMode     string
	Resolved          Selection
	ConfigSHA256      string
	TranslationID     string
}

// Controls names the controls a selection requires.
type Controls struct {
	Model     bool
	Effort    bool
	Mode      bool
	Connector bool
}

// Capture is the one resolved selection of a preview.
type Capture struct {
	Selection  Selection
	Resolution Resolution
	Required   Controls
}

// Promotion is the explicit Send of a preview.
type Promotion struct {
	Selection  Selection
	Resolution Resolution
	Required   Controls
	Prompt     string
}

// Handle names the retained turn of a promoted preview.
type Handle struct {
	ID      string
	Binding Binding
}

// Request is the model a host asks for; an absent field takes the
// configured default.
type Request struct {
	Harness *string
	Model   *string
	Effort  *string
	Mode    *string
}
