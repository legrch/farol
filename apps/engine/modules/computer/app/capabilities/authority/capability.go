// Package authority owns the change of the Computer's authority: whether a
// change may run now, the stop of the connector where it must be stopped, the
// durable record of each step of that stop, the stopped settings and the change
// itself. Every answer is done, refused (the change is not applied and nothing
// of the change itself was written or sent) or unknown. A drain may have stopped
// the connector and written the stopped settings before its change is refused or
// lost: the answer says both apart. Unknown is never retried and no step is
// repeated: the stop journal says where it stood.
//
// Every stop is made by the one owner of the connector's stops
// (app/capabilities/start): the halt of a running connector, under whose turn the journal is
// handed its stop, and the lifecycle's Stop of an idle one.
//
// The order of the locks is: the reservation (app/capabilities/reservation),
// which is only ever tried, then the connector's slot, then the turn of a halt,
// then one at a time the settings owner's turn (inside which the stop journal's
// lock is taken), the stop journal's, the lifecycle's, the connector's or the
// receipt's own. The change has no lock of its own. Inside the settings turn
// this capability is called back only to record the intent and to say whether
// the stop may write, and neither takes the reservation.
package authority

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeInput       = "SETTINGS_INPUT_INVALID"
	codeUnavailable = "SETTINGS_UNAVAILABLE"
	codeWrite       = "SETTINGS_WRITE_FAILED"
	codeTransition  = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeUnconfirmed = "CONNECTOR_STOP_UNCONFIRMED"
	// An original stop that this core could not finish restricts it. Waiting
	// changes nothing: the next core is not bound by it.
	codeStopUnfinished = "AUTHORITY_STOP_UNFINISHED"
)

var (
	_ capabilityport.GuideAuthority = (*Capability)(nil)
	_ capabilityport.ResumeFolders  = (*Capability)(nil)
)

// Outcome is the answer to one command, with the document as it then stands.
type Outcome struct {
	Status   Status
	Code     string
	Document *document.Object
}

// Deps are the owners around one change.
type Deps struct {
	Records    capabilityport.AuthorityRecords
	Stops      capabilityport.OriginalStops
	Continuity repoport.ContinuityCustody
	Lifecycle  capabilityport.ExecutionLifecycle
	// Starts is the owner of the connector's starts and stops. It is composed
	// after this one.
	Starts capabilityport.AuthorityStarts
	// Reservation is the one holder of a change. It is composed before this one.
	Reservation capabilityport.AuthorityReservation
	Session     capabilityport.AuthoritySession
	// Resume hears that a stop was confirmed, and whether it ended a live
	// connector: one with an open session, also where its client had died.
	Resume  capabilityport.SessionEnd
	Desktop capabilityport.Admissions
	// Folders makes what an admitted command of the owner asks of the folders.
	// What it asks of the settings is made by Records.
	Folders capabilityport.AuthorityFolders
	// BuildID is the build this process is.
	BuildID string
	// Codex checks what a command names before that is admitted.
	Codex capabilityport.AuthorityCodex
	// Slot is the connector's one task as a check holds it.
	Slot capabilityport.AuthoritySlot
	// Connection is told as a command of the owner begins, and as it was answered.
	Connection capabilityport.ConnectionEvents
	Now        func() time.Time
	// IDs name an original stop and each of its effects.
	IDs clientport.FreshIDs
	// Observer takes the log line of a folder that a check of the guide found
	// changed.
	Observer clientport.AuthorityObserver
	// Runtime names the desktop's runtime to a check of the resume; empty is an
	// offline one, as is none.
	Runtime capabilityport.Admissions
}

// Capability is the one owner of a change of the Computer's authority.
type Capability struct {
	deps Deps
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Capability {
	return &Capability{deps: deps}
}

func (s *Capability) answer(ctx context.Context, status Status, code string) Outcome {
	var shown *document.Object
	if s.deps.Records != nil {
		shown = s.deps.Records.Current(ctx)
	}
	return Outcome{
		Status:   status,
		Code:     code,
		Document: shown,
	}
}

func (s *Capability) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

func (s *Capability) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}

// folderFacts is the desktop's admissions as the folders' owner asks them, now that
// the change is made.
func (s *Capability) folderFacts(connecting bool) folder.Facts {
	held := s.deps.Desktop.Facts()
	return folder.Facts{
		Connecting: connecting,
		Closed:     held.Closed,
	}
}
