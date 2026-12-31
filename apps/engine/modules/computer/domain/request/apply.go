package request

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Change describes a validated rule or edit and its write conditions.
type Change struct {
	// Kind is the kind as the settings policy names it, empty for a change that
	// the settings owner makes from what it found itself.
	Kind string
	// Revision, when set, is the revision the change was decided over.
	Revision *uint64
	// Generation, when set, is the approval of the computer it was decided over.
	Generation *uint64
	// Closed says that the desktop's admission was closed when the change was
	// decided. It is refused once the rule has answered.
	Closed bool
	// Rule is a change a domain rule decides over the current document. Its
	// refusal is answered as its own code.
	Rule settings.Change
	// Edit is a change the write makes; one it cannot make is invalid input.
	Edit settings.Change
	// Require is what the document must still hold for the measured values.
	Require func(*document.Object) bool
	// SkipUnchanged writes nothing for a rule that changes nothing. Otherwise
	// the document is written as it is, so that the invalidations still run.
	SkipUnchanged bool
	// Supersedes: the saved document gets a new revision also where the change
	// changes nothing, so that nothing decided before it can be saved after it.
	Supersedes bool
	// Holds is what a ruled document must hold to be this change's answer.
	Holds func(next, before *document.Object) bool
	// Proven says the rule proved what became of a pending app check.
	Proven bool
	// Settle is a credential settlement: written only over the durable document
	// it was decided over.
	Settle bool
	// Host is a trusted check of the Codex host.
	Host bool
	// Finishing moves setup to finished, which the first time needs Proof.
	Finishing bool
	Proof     func(*document.Object) bool
	// Keep is the owner's word that the saved settings are what he wants: it ends
	// every hold, once it is saved. No other change does.
	Keep bool
}

// Over is the change as decided over that revision.
func (c Change) Over(revision uint64) Change {
	c.Revision = &revision
	return c
}

// Recordable reports a change the desktop may ask for by itself: what it measured
// and what the owner prefers. Any other kind is refused, a new one too: a change
// of the authority belongs to its owner, and the records of the key, the connector
// and the edits to theirs.
func (c Change) Recordable() bool {
	switch c.Kind {
	case "general", "visitStep", "journey", "observeChatGpt", "selectClient", "selectApp":
		return true
	}
	return false
}

// Formed reports a change of one rule or one edit.
func (c Change) Formed() bool {
	return (c.Rule == nil) != (c.Edit == nil)
}

// Decided is the rule or the edit: what is announced and written.
func (c Change) Decided() settings.Change {
	if c.Rule != nil {
		return c.Rule
	}
	return c.Edit
}

// Pinned reports a document of the approval the change was decided over.
func (c Change) Pinned(current *document.Object) bool {
	return c.Generation == nil || current != nil && current.Count("computer.generation") == *c.Generation
}

// Current reports a document that is still the one the change was decided over.
func (c Change) Current(current *document.Object) bool {
	if c.Revision != nil && (current == nil || current.Count("revision") != *c.Revision) {
		return false
	}
	return c.Pinned(current)
}

// Required reports a document that holds what Require asks of it.
func (c Change) Required(current *document.Object) bool {
	return c.Require == nil || current != nil && c.Require(current)
}

// Ruled is what the rule makes of before, where that holds and the desktop's
// admission was open. settings.RuleCode names the refusal.
func (c Change) Ruled(before *document.Object) (*document.Object, error) {
	next, err := c.Rule(before)
	switch {
	case err != nil:
		return nil, err
	case c.Holds != nil && !c.Holds(next, before):
		return nil, errUnheld
	case c.Closed:
		return nil, settings.AuthorityMoved
	}
	return next, nil
}

// Superseded is write as this change has it made.
func (c Change) Superseded(write settings.Change) settings.Change {
	if c.Supersedes {
		return settings.Superseding(write)
	}
	return write
}

// errUnheld is a ruled document that is not the change's answer.
var errUnheld = errors.New(settings.CodeUnavailable)

// Applied is the change over one document, judged as the writer judges it. What
// needs the file, the turn or the marks is the writer's alone. settings.RuleCode
// names a refusal.
func (c Change) Applied(before *document.Object) (*document.Object, error) {
	switch {
	case !c.Formed():
		return nil, settings.InputInvalid
	case !c.Current(before):
		return nil, settings.AuthorityMoved
	case !c.Required(before):
		return nil, settings.InputInvalid
	case before == nil:
		return nil, errUnheld
	}
	write := c.Edit
	if c.Rule != nil {
		next, err := c.Ruled(before)
		if err != nil {
			return nil, err
		}
		write = func(*document.Object) (*document.Object, error) { return next, nil }
	}
	return c.Superseded(write)(before)
}
