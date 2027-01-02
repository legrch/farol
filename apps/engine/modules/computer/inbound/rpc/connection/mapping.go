package connection

import (
	"strings"
	"time"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/gen/computer/v1"
)

var statuses = map[connectioncap.Status]string{
	connectioncap.Done:    "done",
	connectioncap.Refused: "refused",
	connectioncap.Unknown: "unknown",
}

// text is a string of a file or a process as a message holds it.
func text(held string) string {
	return strings.ToValidUTF8(held, "\uFFFD")
}

func stopSettles(out connection.Outcome) *bool {
	if !out.StopSettles || out.Status != connectioncap.Unknown {
		return nil
	}
	return &out.StopSettles
}

func optional(held string) *string {
	if held == "" {
		return nil
	}
	held = text(held)
	return &held
}

// millis is a time as the wire spells it, absent where there is none.
func millis(at time.Time) *int64 {
	if at.IsZero() {
		return nil
	}
	spelled := at.UnixMilli()
	return &spelled
}

func attempt(held *connection.Attempt) *computer.ConnectorAttempt {
	if held == nil {
		return nil
	}
	return &computer.ConnectorAttempt{
		RequestId:   text(held.RequestID),
		OperationId: text(held.OperationID),
		Unknown:     held.Unknown,
	}
}

func evidence(held *connection.Evidence) *computer.ConnectorEvidence {
	if held == nil {
		return nil
	}
	return &computer.ConnectorEvidence{
		RuntimeGeneration:  text(held.RuntimeGeneration),
		ComputerGeneration: held.ComputerGeneration,
		BuildId:            text(held.BuildID),
	}
}

func binding(held identity.Binding) *computer.ConnectorBinding {
	return &computer.ConnectorBinding{
		BuildId:             text(held.BuildID),
		ProfileId:           text(held.ProfileID),
		BackendGeneration:   text(held.BackendGeneration),
		RuntimeId:           text(held.RuntimeID),
		ConnectorGeneration: text(held.ConnectorGeneration),
	}
}

// session is nil where none was opened in this run.
func session(held connector.Session) *computer.ConnectorSession {
	if held == (connector.Session{}) {
		return nil
	}
	return &computer.ConnectorSession{
		Binding: binding(held.Binding),
		Open:    held.Open,
		Ended:   optional(string(held.Ended)),
	}
}

func restarts(taken connector.Restarts) []*computer.ConnectorRestart {
	told := make([]*computer.ConnectorRestart, 0, len(taken))
	for _, at := range taken {
		if at > 0 {
			told = append(told, &computer.ConnectorRestart{AtMillis: uint64(at)})
		}
	}
	return told
}
