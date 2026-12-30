package process

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Seal is immutable correlation from a trusted prepared native launch. It is
// never supplied by a request and is not itself permission or confinement proof.
type Seal struct {
	Digest, WorkspaceID, Root, Cwd string
	RootIdentity                   authority.RootIdentity
	Write                          bool
	Full                           bool
}

// Intent is the exact launch one operation publishes before its effects.
type Intent struct {
	OperationID string
	Binding     authority.Binding
	Seal        Seal
	Deadline    time.Time
}

// ConnectorScope is immutable correlation selected by trusted root. It grants
// no admission, host qualification, execution or recovery authority. All
// fields are scalar values; the repository adapter retains an exact copy.
type ConnectorScope struct {
	ConnectionID                   string
	Host                           connector.Host
	OwnerID, ComputerID, CallID    string
	ComputerGeneration, Generation uint64
}

// BelongsTo interprets only legacy records without the field as ChatGPT's.
func (s ConnectorScope) BelongsTo(connection string) bool {
	return Identifier(connection) && (s.ConnectionID == connection || s.ConnectionID == "" && connection == "chatgpt")
}
