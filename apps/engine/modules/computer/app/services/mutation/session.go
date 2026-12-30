package mutation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Records is the root's operation ledger: the connector's recovery ledger and
// the view its edits use.
type Records interface {
	repo.ConnectorLedger
	Mutations() (repo.Ledger[*Attempt], error)
}

// Writer is the root's mutation owner as it is now. The zero value is a
// composition without one.
type Writer struct {
	Records Records
	// Joined reports that the owner serves this connector's root.
	Joined     bool
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
}

// Editing reports that the connector has an edit ledger. A foreign ledger
// still has to refuse edits that arrive on its route.
func (w Writer) Editing() bool { return w.Records != nil }

// Serves reports whether this root can use the ledger.
func (w Writer) Serves() bool { return w.Editing() && w.Joined }

// WriterOf is a mutation owner as the composing root reads it: its records,
// whether it serves that root, and its write owners. The zero records stay
// absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, joined bool, writes capability.MutationOwners) Writer {
	var none R
	if records == none {
		return Writer{}
	}
	return Writer{Records: records, Joined: joined, Repository: writes.Repository, Native: writes.Native, Digester: writes.Digester}
}

// Session is the root's mutation owner as the connector session asks for the
// home its slot belongs to, and the edits of that slot. A function is read when
// it is called.
type Session struct {
	Writer   func() Writer
	Identify func() client.ConnectorIdentity
	Shell    func() (capability.ShellSelection, process.NativeRefusalReason)
	Clock    func() port.Clock
	// Lock gives each engine a gate of its own.
	Lock  func() Gate
	Valid func(string) bool
	// Unavailable is the refusal of a read without a live slot.
	Unavailable func() error
}

var _ client.ConnectorHome = Session{}

func (s Session) writer() Writer {
	if s.Writer == nil {
		return Writer{}
	}
	return s.Writer()
}

// Identity is the root identity as it is now.
func (s Session) Identity() client.ConnectorIdentity { return s.Identify() }

// Ledger is the composed mutation ledger of this root.
func (s Session) Ledger() repo.ConnectorLedger {
	w := s.writer()
	if !w.Serves() {
		return nil
	}
	return w.Records
}

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (s Session) Composition() client.ConnectorComposition {
	w := s.writer()
	shell, reason := s.Shell()
	if shell != nil {
		reason = ""
	}
	return client.ConnectorComposition{Write: w.Editing(), Shell: shell != nil && w.Editing(), ShellRefusal: reason,
		Foreign: w.Editing() && !w.Joined}
}

// Connector is the connector mutation operations over the root's current state.
func (s Session) Connector() *Connector { return NewConnector(s.dependencies()) }

// dependencies reads the root's current state. Without this root's ledger the
// operations refuse.
func (s Session) dependencies() ConnectorDependencies {
	d := ConnectorDependencies{Valid: s.Valid, Unavailable: s.Unavailable}
	if s.Identify == nil {
		return d
	}
	id := s.Identify()
	d.OwnerID, d.ComputerID, d.ProfileID, d.Clock = id.OwnerID, id.ComputerID, id.ProfileID, s.Clock()
	w := s.writer()
	if !w.Serves() {
		return d
	}
	view, err := w.Records.Mutations()
	if err != nil {
		return d
	}
	d.Ledger, d.Gate = view, s.Lock
	d.Repository, d.Native, d.Digester = w.Repository, w.Native, w.Digester
	return d
}
