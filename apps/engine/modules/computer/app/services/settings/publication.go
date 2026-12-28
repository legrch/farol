package settings

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// writing is one admitted change on its way to the file.
type writing struct {
	change settings.Change
	fence  repo.DocumentFence
	// fresh is a trusted host check, which the floor does not withdraw.
	fresh  bool
	proven bool
	// settling is the stop of an unknown runtime, which settle alone writes.
	settling bool
	// adopt reports a write as applied when only its first readback failed.
	adopt bool
	// keep is the owner's word that what is saved is what he wants.
	keep bool
	// measured is a change that states what was measured of the Codex host, which
	// its publication carries.
	measured bool
}

// sourceChanged is a durable document that is no longer the one a credential
// settlement was admitted against. It carries what the check read.
type sourceChanged struct{ durable *document.Object }

func (sourceChanged) Error() string { return "settings file moved on" }

// moves reports that a change moves what is being served: the approval, or what
// running Tasks were given. measured is a change that states a measurement.
func (s *Service) moves(ctx context.Context, before, candidate, original *document.Object, measured bool) (bool, error) {
	if err := s.unmoved(original); err != nil {
		return false, err
	}
	// Before the authority is attached nothing is served that could be
	// withdrawn.
	if s.authority == nil {
		return false, nil
	}
	same, err := settings.SameApproval(before, candidate)
	if err != nil || !same {
		return !same, err
	}
	// A measurement travels with the change that states it, unless nothing can be
	// served now: a measurement alone refuses no write. After any other write
	// amend tells it to the publication in force.
	if measured && s.tellable(ctx) {
		return true, s.unmoved(original)
	}
	if s.deps.Tasks == nil {
		return false, errTasks
	}
	changed, err := s.deps.Tasks.Changed(ctx, before, candidate)
	if err != nil {
		return false, err
	}
	return changed, s.unmoved(original)
}

// tellable reports a measurement that no publication has carried, where one could
// carry it now.
func (s *Service) tellable(ctx context.Context) bool {
	return s.authority != nil && s.behind() && !s.lost() && s.doubted == nil && !s.restricted(ctx)
}

// amend tells the publication that serves the saved document what was measured
// since, after a write that withdrew nothing. That is no part of the write: a
// failure changes nothing in its answer, and the next write tries again.
func (s *Service) amend(ctx context.Context) {
	if s.tellable(ctx) {
		_ = s.amending(ctx)
	}
}

// errServed joins the failure of a withdrawal after which not even the engine
// can say that the approval is no longer served.
var errServed = errors.New("settings: the approval may still be served")

// withdraw stops serving the approval and shows that: none is served in any
// state from here on, whether or not a publication follows, and also where the
// call failed, since it may have taken effect. Where it failed for anything but
// a Stop, the engine holds by itself.
func (s *Service) withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	publisher, err := s.authority.Withdraw(ctx)
	if err != nil && !refusedByStop(err) && s.authority.Hold(context.WithoutCancel(ctx)) != nil {
		err = errors.Join(err, errServed)
	}
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	return publisher, err
}

// serving records that a publication is about to be asked: none is owed, and
// the withdrawal before it is used up.
func (s *Service) serving() {
	s.withdrawn, s.inherited = false, false
	s.mu.lock()
	s.owed, s.heldBack = false, false
	s.mu.unlock()
}

// refusedByStop says a pending original Stop is what refused a serving call.
// The refusal names it, so a Stop that is over before the refusal is judged
// changes nothing. The serving authority answers nothing then: nothing is
// served, nothing is in doubt and the document stays as readable as it was.
func refusedByStop(err error) bool {
	return errors.Is(err, journal.ErrStopPending) && failure.Of(err) != failure.Unknown
}

// restricted says an original Stop is pending now, which refuses every serving
// call. Only for what was not asked: a refused call is judged by its refusal.
func (s *Service) restricted(ctx context.Context) bool {
	if s.deps.Stops == nil {
		return false
	}
	restricted, err := s.deps.Stops.StopRestricted(ctx)
	return err == nil && restricted
}

// unwritten says that a Stop begun after the withdrawal had the store refuse the
// publication before writing: the approval stays withdrawn, nothing is in doubt.
func (s *Service) unwritten(err error) bool {
	if !refusedByStop(err) {
		return false
	}
	s.withdrawn = true
	return true
}

// unserved records that a Stop kept a publication from being made: the approval
// is still owed. The caller holds the turn.
func (s *Service) unserved() {
	s.mu.lock()
	s.owed = true
	s.mu.unlock()
}

// distrust keeps the failure of a serving call: it may have completed, so it
// is not made again.
func (s *Service) distrust(err error) {
	s.lose()
	s.cut = &cut{err: err}
}

// doubt keeps the failure of a withdrawal. It takes away only, so the writer
// goes on: it saves what takes access away and serves nothing.
func (s *Service) doubt(err error) {
	if s.deps.Delivery && s.doubted == nil {
		s.doubted = err
	}
}

// PublishCommand is what the desktop's call for a publication carries.
type PublishCommand struct {
	// Withheld says that the engine before this one withheld a change which nobody
	// can name, and Unanswered are the owner's changes it gave no answer to.
	Withheld   bool
	Unanswered []Asked
	// Measured is the input of a check the desktop made by itself, nil where it
	// made none. With it nothing is withdrawn or published: the publication that
	// serves the document is told what it now says more.
	Measured []byte
}

// left is what the engine before this one left open. A change that cannot be read
// counts as one that nobody can name.
func (c PublishCommand) left() WithholdCommand {
	left := WithholdCommand{Unknown: c.Withheld}
	for _, open := range c.Unanswered {
		change, err := open.Decided()
		if err != nil || !admission.Applied(open.Kind) {
			left.Unknown = true
			continue
		}
		left.Changes = append(left.Changes, change)
	}
	return left
}

// PublishResult is its answer.
type PublishResult struct{ Outcome }

// Publish withdraws the served approval and publishes the current one: what a
// new host does before anything may use it. A command with a measurement only
// takes that.
//
// What was left open is withheld before anything that can refuse the publication:
// a later one is made without it.
func (s *Service) Publish(ctx context.Context, command PublishCommand) (*PublishResult, error) {
	if left := command.left(); left.Unknown || len(left.Changes) > 0 {
		if _, err := s.Withhold(ctx, left); err != nil {
			return nil, err
		}
	}
	if command.Measured != nil {
		return &PublishResult{s.remeasure(ctx, command.Measured)}, nil
	}
	// Only a publication withdraws what a connector that runs is bound to.
	if s.deps.Publication != nil {
		release, code := s.deps.Publication(ctx)
		if release == nil {
			return &PublishResult{s.refused(code)}, nil
		}
		defer release()
	}
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &PublishResult{s.refused(codeReadFailed)}, nil
	}
	return &PublishResult{s.judged(s.serve(ctx))}, nil
}

// remeasure takes a check nobody asked for, and tells the publication in force
// where that is to carry it.
func (s *Service) remeasure(ctx context.Context, checked []byte) Outcome {
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return s.refused(codeReadFailed)
	}
	if current := s.current(); current == nil || !s.recheck(current, checked) {
		return s.refused(codeInvalid)
	}
	untold := s.authority != nil && !s.lost() && s.behind() && s.amending(ctx) != nil
	// A state is shown all the same: what is wanted of the desktop changed.
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	if untold {
		return s.judged(s.refused(codeUnavailable))
	}
	return s.judged(s.done())
}

// serve is Publish over a readable document, for a caller that holds the turn.
func (s *Service) serve(ctx context.Context) Outcome {
	current := s.current()
	if current == nil || s.lost() || s.doubted != nil || s.authority == nil {
		return s.refused(codeUnavailable)
	}
	if !s.covered(s.floored(current)) {
		// Held back. While a Stop restricts, that is still what is answered.
		if s.restricted(ctx) {
			return s.refused(codeAuthority)
		}
		switch err := s.unpublish(ctx); {
		case refusedByStop(err):
			return s.refused(codeAuthority)
		case err != nil:
			return s.unknown(codeUnavailable)
		}
		return s.refused(codeUnavailable)
	}
	publisher, err := s.withdraw(ctx)
	if refusedByStop(err) {
		s.unserved()
		return s.refused(codeAuthority)
	}
	if err == nil {
		s.serving()
		err = s.publishing(ctx, publisher, s.floored(current))
		if s.unwritten(err) {
			s.unserved()
			return s.refused(codeAuthority)
		}
	}
	if err != nil {
		// A serving call may have taken effect: it is not made again. A failed
		// publication fences the writer too, as it may serve.
		switch {
		case publisher == nil:
			s.doubt(err)
		case s.deps.Delivery:
			s.distrust(err)
		}
		return s.unknown(codeUnavailable)
	}
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	return s.done()
}

// unpublish withdraws what is published over a document that is held back, and
// may be there from before it was. A Stop that restricts refuses the call after
// the engine has ended the publication for itself; the next publication or change
// after that Stop asks it again, a restore does not. The caller holds the turn and
// has found no withdrawal in doubt.
func (s *Service) unpublish(ctx context.Context) error {
	if !s.inherited || s.withdrawn {
		return nil
	}
	_, err := s.withdraw(ctx)
	switch {
	case err == nil:
		s.withdrawn = true
	case !refusedByStop(err):
		s.doubt(err)
	}
	return err
}

// takes reports a candidate that only takes access away. The computer's name
// and the chosen Codex are published too and no comparison of approvals weighs
// them: the name stays, and the Codex stays or is forgotten, which takes a route
// to the owner's files and account whether or not a Task route stood on it.
// What the document itself shows as taken counts where the approvals cannot say
// it: a folder saved without its identity, commands with no folder left, more
// exclusions than one narrowing holds.
func takes(before, candidate *document.Object) bool {
	if candidate.Text("computer.name") != before.Text("computer.name") || !sameChoice(before, candidate) {
		return false
	}
	if settings.Narrows(before, candidate) {
		return true
	}
	return settings.Covers(before, candidate) && takesAway(before, candidate)
}

// takesAway reports a candidate that takes something away, whatever else it
// gives: of the approval, of the commands the owner chose, or the chosen Codex.
// The same document takes nothing, also where its exclusions are more than one
// narrowing holds, so that no comparison of approvals says so.
func takesAway(before, candidate *document.Object) bool {
	if document.Same(before, candidate) {
		return false
	}
	forgets := before.At("nativeHosts.codex") != nil && candidate.At("nativeHosts.codex") == nil
	return forgets || settings.FewerCommands(before, candidate) || !settings.Covers(candidate, before)
}

// sameChoice reports that after chooses no other Codex than before: each member
// it holds of one is what before held, or dropped with what it proved.
func sameChoice(before, after *document.Object) bool {
	held, now := before.At("nativeHosts.codex"), after.At("nativeHosts.codex")
	if now == nil {
		return true
	}
	return held != nil && !slices.ContainsFunc(now.Keys(), func(name string) bool {
		return now.Get(name) != nil && !document.Same(held.Get(name), now.Get(name))
	})
}

// commit is the one order of a write: the change, every invalidation, the
// refusal that protects an unknown connector outcome, the withdrawal of a
// moved approval, the replacement, its readback and the publication.
//
// What the owner takes away is marked on disk before all of that. The mark goes
// once the change is known as saved, and a change that is neither saved nor
// marked is answered as one that only this engine withholds.
//
// The owner's word for the saved settings ends the mark first: nothing in them
// changes with it, and a mark that cannot be ended would hold them again after a
// restart. Then the word is refused and the hold stays.
func (s *Service) commit(ctx context.Context, w writing) Outcome {
	if w.keep && !s.unmark() {
		s.settleMark()
		refused := s.refused(codeWriteFailed)
		// A removal that the disk has not answered may still take the mark away.
		if s.marking != nil && s.heldAlone() {
			refused.Code = heldHere[Refused]
		}
		return s.judged(refused)
	}
	outcome := s.store(ctx, w)
	var asked *settings.Reduction
	if byOwner(ctx) {
		asked, s.announced = s.announced, nil
	}
	s.settleMark()
	// His word took the mark off before the save that failed.
	if outcome.Status != Done && (s.unkept(asked) || w.keep && s.heldAlone()) {
		outcome.Code = heldHere[outcome.Status]
	}
	return s.judged(outcome)
}

func (s *Service) store(ctx context.Context, w writing) Outcome {
	original := s.current()
	if original == nil {
		return s.refused(codeUnavailable)
	}
	before := s.floored(original)
	s.mu.lock()
	floor := s.floor
	s.mu.unlock()
	candidate, err := settings.Publication(before, w.change, settings.Write{Floor: floor, Fresh: w.fresh, Proven: w.proven, Settling: w.settling,
		Unstopped: ctx.Value(capability.NothingStopped{}) != nil})
	switch {
	case errors.Is(err, settings.ConnectorUnknown):
		return s.refused(codeUncertain)
	case err != nil:
		return s.refused(codeInvalid)
	}
	if byOwner(ctx) {
		s.announced = nil
		if takesByHim(before, candidate) {
			s.announced = &settings.Reduction{Before: before, Lowered: candidate}
		}
	}
	if !w.keep {
		s.record()
	}
	var publisher peer.DocumentPublisher
	// written: the change is saved and published, or said as held.
	written := false
	defer func() {
		s.owe(ctx, publisher, before, candidate)
		if !written && s.lost() {
			s.refrain(ctx, before, candidate)
		}
	}()
	// called: the writer was asked. sent: the file may have been replaced.
	// attempted: that, or a serving call may have taken effect.
	var called, sent, attempted, reading bool
	// held: that withdrawal failed, and is what the answer says.
	var held string
	publish := func(saved *document.Object) error {
		if s.lost() {
			return settings.WriteUnknown
		}
		// The saved document ends what it no longer grants, and the owner's word
		// for it ends everything, also where a Stop keeps it unpublished.
		ended := s.asked
		if w.keep {
			s.asked = nil
		} else {
			if byOwner(ctx) {
				s.asked = s.rebased(before, saved)
			}
			s.drop(saved)
		}
		// Any other change leaves the rest withdrawn over the saved document, and
		// owed.
		if publisher == nil || !s.covered(saved) {
			return nil
		}
		s.serving()
		err := s.publishing(ctx, publisher, saved)
		if err != nil && !s.unwritten(err) && s.deps.Delivery {
			s.distrust(err)
			if w.keep {
				s.asked = ended
			}
		}
		return err
	}
	settle := func(saved *document.Object) error {
		if !s.adopt(saved) {
			return settings.WriteUnknown
		}
		return nil
	}
	err = func() error {
		changed, err := s.moves(ctx, before, candidate, original, w.measured)
		if err != nil {
			return err
		}
		// unrecorded lets the write through, unpublished, over the withdrawal
		// that failed with err.
		unrecorded := func() {
			s.mu.lock()
			s.heldBack = true
			s.mu.unlock()
			held = codeHeld
			if errors.Is(err, errServed) {
				// The old access may be served: a failure from here on does not
				// read as one that changed nothing.
				held, attempted = codeServed, true
			} else {
				s.withdrawn = true
			}
			publisher = nil
		}
		if (changed || s.confirms(ctx)) && s.authority != nil {
			// A withdrawal that failed is not asked again.
			calling := s.doubted == nil
			if err = s.doubted; calling {
				publisher, err = s.withdraw(ctx)
			}
			switch {
			case err == nil:
				s.withdrawn = true
			case refusedByStop(err):
				// Nothing is served while the Stop restricts, and what this
				// write was to take away stays held after it. Access that is
				// only taken away is saved all the same, unpublished.
				s.keep(ctx, before, candidate)
				if ctx.Value(capability.NothingStopped{}) == nil || !settings.Covers(before, candidate) {
					return err
				}
				publisher = nil
			case takes(before, candidate):
				// What only takes away is saved whatever the withdrawal came
				// to, unpublished, and nothing is published before the owner
				// writes again.
				s.doubt(err)
				s.keep(ctx, before, candidate)
				unrecorded()
			case !calling && !changed:
				// Nothing is moved that a publication holds, as when the same
				// reduction is asked again: it is saved, and said as held.
				unrecorded()
			default:
				attempted = calling
				s.doubt(err)
				s.refrain(ctx, before, candidate)
				return err
			}
		}
		if err := s.unmoved(original); err != nil {
			return err
		}
		called = true
		sent, err = s.deps.Documents.Save(candidate, repo.DocumentFence{
			BeforeWrite: func() error {
				if w.fence.BeforeWrite != nil {
					if err := w.fence.BeforeWrite(); err != nil {
						return err
					}
				}
				return s.unmoved(original)
			},
			BeforePublication: func() error {
				if err := s.unmoved(original); err != nil {
					return err
				}
				if w.fence.BeforePublication != nil {
					return w.fence.BeforePublication()
				}
				return nil
			},
		})
		attempted = attempted || sent
		if err != nil {
			return err
		}
		reading = true
		saved, err := s.deps.Documents.Load()
		if err != nil {
			return err
		}
		if saved == nil || !document.Same(saved, candidate) {
			return errReadBack
		}
		reading = false
		if err := publish(saved); err != nil {
			return err
		}
		return settle(saved)
	}()
	saved := func() Outcome {
		written = true
		if held != "" {
			// Said with every state from here on: only the next engine publishes.
			s.mu.lock()
			s.holding = held
			s.mark()
			s.mu.unlock()
		}
		switch held {
		case codeServed:
			return s.unknown(held)
		case codeHeld:
			return s.outcome(Done, held)
		}
		if publisher == nil {
			s.amend(ctx)
		}
		return s.done()
	}
	if err == nil {
		return saved()
	}
	failed := func(code string) Outcome {
		if attempted {
			return s.unknown(code)
		}
		return s.refused(code)
	}
	if s.lost() {
		s.lose()
		return failed(codeWriteFailed)
	}
	if !called {
		return failed(codeWriteFailed)
	}
	// The save may have landed before its readback failed: what the file holds
	// is the truth, and the document read before is only a fallback. After a
	// sent save it is only what is shown.
	reloaded, loadErr := s.deps.Documents.Load()
	if loadErr != nil {
		reloaded = nil
	}
	fallback := reloaded
	var moved sourceChanged
	if fallback == nil && errors.As(err, &moved) {
		fallback = moved.durable
	}
	unread, file := false, fallback
	if fallback == nil {
		// What was not sent left the file as it was.
		fallback, unread, file = before, sent, s.inFile()
	}
	if !s.reread(fallback, file, unread) {
		s.lose()
		return failed(codeWriteFailed)
	}
	// A credential settlement only: the fallback read returning exactly the
	// saved document is the proof the first readback would have given. A write
	// that withdrew authority keeps the stricter rule.
	if w.adopt && reading && publisher == nil && reloaded != nil && document.Same(reloaded, candidate) {
		if publish(reloaded) == nil && settle(reloaded) == nil {
			return saved()
		}
		if s.lost() {
			s.lose()
		}
		return failed(codeWriteFailed)
	}
	// A fence refusal wrote nothing, and names its reason.
	switch {
	case errors.Is(err, errIncomplete):
		return failed(codeIncomplete)
	case errors.Is(err, errLease):
		return failed(codeLeaseLost)
	}
	return failed(codeWriteFailed)
}
