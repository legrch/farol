package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// stamp is a moment as the saved settings spell it.
func stamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

var statuses = map[Status]connector.RecordStatus{
	Done:    connector.RecordDone,
	Refused: connector.RecordRefused,
	Unknown: connector.RecordUnknown,
}

// recorded is the owner's answer as a neighbour keeps it, with what a credential
// settlement found.
func (o Outcome) recorded() connector.Recorded {
	status, known := statuses[o.Status]
	if !known {
		status = connector.RecordUnknown
	}
	return connector.Recorded{
		Status:        status,
		Code:          o.Code,
		Document:      o.Document,
		SourceChanged: o.SourceChanged,
	}
}
