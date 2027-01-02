package resume

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Farol settles an unknown file outcome itself, as the first step of a run:
// wait until nothing is busy, stop a running connector through the confirmed
// drain and save that, then run the ordinary access check of the folder. The
// saved drained runtime is what is owed, so it outlives the mark and the
// process. The write is never repeated, and no one is asked to confirm anything.

// mark is the present unknown file mark.
type mark struct {
	connector.Reverify
	// pause is the pending wait.
	pause *pause
}

// pause is one wait. A delay after a failed check is not cut short.
type pause struct {
	delay bool
}

// reverified is what the step over the mark left to the run. The zero value: no
// mark. An outcome ends the run. Otherwise the marked folder passed its check,
// and restore says that a running connector was stopped for it.
type reverified struct {
	outcome outcome
	passed  bool
	restore bool
}

// marked is the document while it carries an unknown file mark, nil otherwise.
func (s *Capability) marked() *document.Object {
	if held := s.current(); held != nil && held.Flag("setup.computer.outcomeUnknown") {
		return held
	}
	return nil
}

func (s *Capability) remember(check connector.FolderCheck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shown = check
}

func (s *Capability) show(check connector.FolderCheck) {
	if s.mark.Check == check {
		return
	}
	s.mark.Check = check
	s.remember(check)
	s.changed()
}

// marking reports a connection that the check of the present mark keeps back
// and that Farol gives back once it passed: the one it stopped for the check, or
// one that the launch may resume.
func (s *Capability) marking() bool {
	if s.mark == nil || s.mark.Check != connector.CheckingFolder && s.mark.Check != connector.WaitingFolder {
		return false
	}
	s.mu.Lock()
	launch := s.launch
	s.mu.Unlock()
	held := s.current()
	if launch == nil || held == nil || !(s.mark.Restore || launch.PreviousRunClean || launch.Successor) {
		return false
	}
	saved, err := settings.Restorable(held)
	return err == nil && connector.Resumable(saved)
}

// drop forgets the mark and its wait.
func (s *Capability) drop() {
	s.disarm()
	s.mark = nil
	s.remember("")
}

func (s *Capability) pause(delay bool) {
	s.disarm()
	s.mark.pause = &pause{delay}
	s.arm()
}

// wait costs no attempt: look again after the delay or the next command.
func (s *Capability) wait() reverified {
	s.pause(false)
	s.show(connector.WaitingFolder)
	return reverified{outcome: waiting}
}

// unconfirmed: a stop whose end is unknown is never tried again.
func (s *Capability) unconfirmed() reverified {
	s.show(connector.StopUnconfirmed)
	return reverified{outcome: checkFailed}
}

// unknown: a check or a record that may have happened, and that reading the
// file did not settle, is not sent again while the mark stands, and neither is
// a check after the last attempt ended so. Nothing is withdrawn. A later look
// only reads the document, and the window offers the ordinary check of the
// folder.
func (s *Capability) unknown() reverified {
	s.show(connector.FailedFolder)
	return reverified{outcome: unknown}
}

func (s *Capability) reverify() reverified {
	first := s.marked()
	if first == nil {
		// The owner's own check or choice ends a mark, and its wait with it. A
		// connector stopped for Farol's check is given back even so, while the
		// saved runtime still says that it is owed.
		if s.mark == nil || s.current() == nil {
			return reverified{}
		}
		restore := s.mark.Restore
		s.drop()
		return reverified{
			passed:  true,
			restore: restore,
		}
	}
	if s.mark == nil {
		s.mark = &mark{Reverify: connector.Reverify{Check: connector.CheckingFolder}}
		s.remember(connector.CheckingFolder)
	}
	if first.Get("computer.pendingEdit") != nil {
		s.mark.Folder = first.Text("computer.pendingEdit.workspaceId")
	}
	if s.mark.Over() || s.mark.pause != nil && s.mark.pause.delay {
		return reverified{outcome: checkFailed}
	}
	s.disarm()
	s.mark.pause = nil
	if s.deps.Desktop.Facts().Closed || s.ctx.Err() != nil {
		return reverified{outcome: skipped}
	}
	if s.deps.Connector.State().Unresolved || settings.Uncertain(first) {
		return s.unconfirmed()
	}
	if s.busy(first) {
		return s.wait()
	}
	if s.mark.Spent() {
		return s.giveUp(first)
	}
	s.show(connector.CheckingFolder)
	computer, err := settings.Folders(first)
	folder, chosen := settings.Reverified(computer.Workspaces, s.mark.Folder)
	if err != nil || !chosen {
		return s.giveUp(first)
	}
	// Another directory at the path is the owner's to judge. A device number
	// alone moves at every reboot, and the check's path-bound rule ignores it.
	measured, err := s.deps.Folders.Identify(s.ctx, folder.Root)
	// Not measured in time is not another directory: it costs no attempt and
	// nothing is withdrawn.
	if measured != nil && measured.Unread {
		return s.wait()
	}
	if err != nil || measured.Identity.Inode != folder.RootIdentity.Inode {
		return s.giveUp(first)
	}
	held := s.marked()
	if held == nil || s.busy(held) {
		return s.wait()
	}
	// A connection that could not be given back is left running, and nothing is
	// stopped once the document that chose the folder has moved.
	saved, err := settings.Restorable(first)
	stopped, _ := s.drain(first, err == nil && connector.Resumable(saved))
	switch stopped {
	case drainUnconfirmed:
		return s.unconfirmed()
	case drainUnknown:
		return s.unknown()
	}
	before := s.marked()
	if stopped == drainBusy || before == nil || s.busy(before) {
		return s.wait()
	}
	// Nothing is sent after Quit or Close took over while the drain ran.
	if s.ctx.Err() != nil || s.deps.Desktop.Facts().Closed {
		return reverified{outcome: skipped}
	}
	// A drain whose record was refused is a failed attempt without a check.
	answer := capabilityport.ResumeAnswer{Status: connector.RecordRefused}
	revision := before.Count("revision")
	if stopped == drainDone {
		answer = s.deps.Folders.Verify(s.ctx, capabilityport.ResumeVerification{
			WorkspaceID: folder.WorkspaceID,
			Revision:    &revision,
			Confirms:    &measured.Identity,
		})
	}
	passed, unjudged := succeeded(answer.Status, answer.Code), false
	if answer.Status == connector.RecordUnknown {
		// What is unknown is whether the check was recorded, and the file says.
		// Without the mark it was. As it was before, nothing was recorded or
		// judged, and this was one of the ordinary attempts. Anything else
		// settles nothing.
		now := s.deps.Records.Reread(s.ctx)
		if now == nil {
			return s.unknown()
		}
		passed = !now.Flag("setup.computer.outcomeUnknown")
		if !passed && !document.Same(now, before) {
			return s.unknown()
		}
		unjudged = !passed
	}
	// A folder that was not read in time was not judged: it costs no attempt and
	// nothing is withdrawn.
	if answer.Unread {
		return s.wait()
	}
	if passed {
		restore := s.mark.Restore
		s.drop()
		s.changed()
		return reverified{
			passed:  true,
			restore: restore,
		}
	}
	after := s.current()
	s.mark.Failed(answer.Code, after == nil || after.Count("revision") != revision)
	if s.mark.Spent() {
		// A check that judged nothing takes nothing away: only an answered
		// failure gives up.
		if unjudged {
			return s.unknown()
		}
		return s.giveUp(after)
	}
	s.pause(true)
	return reverified{outcome: checkFailed}
}

// giveUp: the last answer is a failure, so the folders lose their checks and
// the window shows the ordinary access problem and its ordinary check action.
// A refused withdrawal is owed until it is recorded; the mark stays. decided is
// the document the answer was given over: once another write has moved it,
// nothing is spent, stopped or withdrawn.
func (s *Capability) giveUp(decided *document.Object) reverified {
	held := s.marked()
	if held == nil || decided == nil || held.Count("revision") != decided.Count("revision") {
		return s.wait()
	}
	s.mark.Spend()
	if s.busy(held) {
		return s.wait()
	}
	// No check is withdrawn while a connector still holds the grant.
	stopped, left := s.drain(held, true)
	switch stopped {
	case drainUnconfirmed:
		return s.unconfirmed()
	case drainBusy, drainUnsaved:
		return s.wait()
	case drainUnknown:
		return s.unknown()
	}
	computer, err := settings.Folders(held)
	if err != nil {
		return s.wait()
	}
	for _, folder := range computer.Workspaces {
		if folder.RootIdentity == nil || folder.AccessCheck == nil {
			continue
		}
		// left follows the revisions of the drain's record and of each
		// withdrawal: anything else that moved the document ends them.
		now := s.marked()
		if now == nil || left == nil || now.Count("revision") != left.Count("revision") {
			return s.wait()
		}
		// Earlier withdrawals can carry the remaining checks to a new generation.
		state, err := settings.Read(now)
		if err != nil {
			return s.wait()
		}
		recorded := s.deps.Checks.Record(context.WithoutCancel(s.ctx), request.Checked(settings.CheckCommand{
			WorkspaceID:        folder.WorkspaceID,
			ExpectedGeneration: state.Computer.Generation,
			Expected:           state.Evidence(state.Folder(folder.WorkspaceID)),
			BuildID:            s.deps.BuildID,
			RootIdentity:       *folder.RootIdentity,
		}))
		switch recorded.Status {
		case connector.RecordRefused:
			return s.wait()
		case connector.RecordUnknown:
			return s.unknown()
		}
		left = recorded.Document
	}
	s.show(connector.FailedFolder)
	return reverified{outcome: checkFailed}
}

// changed tells the listener, where there is one.
func (s *Capability) changed() {
	if s.deps.Connection != nil {
		s.deps.Connection.Moved()
	}
}
