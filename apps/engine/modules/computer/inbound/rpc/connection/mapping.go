package connection

import (
	"strings"
	"time"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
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

func attempt(held *connection.Attempt) *computerv1.ConnectorAttempt {
	if held == nil {
		return nil
	}
	return &computerv1.ConnectorAttempt{
		RequestId:   text(held.RequestID),
		OperationId: text(held.OperationID),
		Unknown:     held.Unknown,
	}
}

func evidence(held *connection.Evidence) *computerv1.ConnectorEvidence {
	if held == nil {
		return nil
	}
	return &computerv1.ConnectorEvidence{
		RuntimeGeneration:  text(held.RuntimeGeneration),
		ComputerGeneration: held.ComputerGeneration,
		BuildId:            text(held.BuildID),
	}
}

func binding(held identity.Binding) *computerv1.ConnectorBinding {
	return &computerv1.ConnectorBinding{
		BuildId:             text(held.BuildID),
		ProfileId:           text(held.ProfileID),
		BackendGeneration:   text(held.BackendGeneration),
		RuntimeId:           text(held.RuntimeID),
		ConnectorGeneration: text(held.ConnectorGeneration),
	}
}

// session is nil where none was opened in this run.
func session(held connector.Session) *computerv1.ConnectorSession {
	if held == (connector.Session{}) {
		return nil
	}
	return &computerv1.ConnectorSession{
		Binding: binding(held.Binding),
		Open:    held.Open,
		Ended:   optional(string(held.Ended)),
	}
}

func restarts(taken connector.Restarts) []*computerv1.ConnectorRestart {
	told := make([]*computerv1.ConnectorRestart, 0, len(taken))
	for _, at := range taken {
		if at > 0 {
			told = append(told, &computerv1.ConnectorRestart{AtMillis: uint64(at)})
		}
	}
	return told
}
