package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Shown is the document, or why it cannot be shown.
type Shown struct {
	Document   *document.Object
	Assessment settings.Assessment
	Steps      settings.Steps
	Folders    access.FolderSet
	Error      string
	Held       string
	// Withheld says that the document grants what a refused write was to take
	// away, so that it is not published until that is settled.
	Withheld bool
	Stays    *reduction.AccessStays
	// Unread says that the file may hold another document than this one: a write
	// was sent and never read back.
	Unread   bool
	Sequence uint64
	Served   settings.Served
}

// Snapshot answers the current document without waiting for a turn.
func (s *Capability) Snapshot(context.Context) *Shown {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown()
}

// shown is the current document under the floor, or why there is none, with
// its place in the order of shown states. The caller holds mu.
func (s *Capability) shown() *Shown {
	if s.held == nil {
		return &Shown{
			Error:    s.fault,
			Held:     s.holding,
			Withheld: s.withheld,
			Sequence: s.sequence,
			Served:   s.served,
		}
	}
	doc := settings.Floored(s.held, s.floor)
	folders := access.Describe(doc)
	// Full commands do not run in the shell that was refused.
	if authority.Commands(doc.Text("computer.commands")) == authority.WorkspaceCommands {
		folders.ShellRefusal = string(s.shellRefusal)
	}
	assessment := settings.Describe(doc, s.deps.BuildID, s.retained)
	if s.unread {
		assessment = assessment.Unread()
	}
	return &Shown{
		Document:   doc,
		Assessment: assessment,
		Steps:      settings.Assess(doc, s.deps.BuildID),
		Folders:    folders,
		Held:       s.holding,
		Withheld:   s.withheld,
		Stays:      s.stays,
		Unread:     s.unread,
		Sequence:   s.sequence,
		Served:     s.served,
	}
}

func (s *Capability) done() Outcome {
	return s.outcome(Done, "")
}

func (s *Capability) refused(code string) Outcome {
	return s.outcome(Refused, code)
}

func (s *Capability) unknown(code string) Outcome {
	return s.outcome(Unknown, code)
}

func (s *Capability) outcome(status Status, code string) Outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restated(Outcome{
		Status: status,
		Code:   code,
	})
}

// restated is the same answer over the state as it is now. The whole state is
// read at once, so that no part of it stands under the number of another. The
// caller holds mu.
func (s *Capability) restated(outcome Outcome) Outcome {
	shown := s.shown()
	return Outcome{
		Status:        outcome.Status,
		Code:          outcome.Code,
		SourceChanged: outcome.SourceChanged,
		Document:      shown.Document,
		Assessment:    shown.Assessment,
		Steps:         shown.Steps,
		Folders:       shown.Folders,
		Sequence:      shown.Sequence,
		Error:         shown.Error,
		Held:          shown.Held,
		Withheld:      shown.Withheld,
		Stays:         shown.Stays,
		Served:        shown.Served,
	}
}
