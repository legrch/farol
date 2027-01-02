package connector

import (
	"context"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Publish attempts the original participant publication ONCE. Pending duplicate
// calls never dispatch another write. All journal IO occurs outside the gate.
// A late commit, lost reply, error or failed readback leaves liveness unavailable;
// there is no activation-from-status, replay or persisted positive restore API.
func (c *Capability) Publish(ctx context.Context) error {
	return c.publish(ctx, false)
}

// publicationUnknown classifies a failure after the journal call was
// dispatched. A clean refusal the journal itself reports keeps its class, and an
// error that already says the effect is unknown passes through untouched.
// Anything else (a lost reply, an unclassified error, a readback that does not
// match) may follow a committed publication, so it is unknown with the
// publication code and the cause stays reachable. cause may be nil.
func publicationUnknown(cause error) error {
	if cause != nil {
		switch kernel.Of(cause) {
		case kernel.Refused, kernel.Unavailable:
			return classify(cause)
		}
		if kernel.Marked(cause) {
			return cause
		}
	}
	return unconfirmed(cause)
}

// journalFailure classifies a failed or unverifiable journal call. Resume
// writes nothing, so only an error that already says unknown stays unknown and
// anything else is a refusal. A publication whose result acknowledges the
// original write is unknown whatever error comes with it; otherwise the rule of
// publicationUnknown applies.
func journalFailure(resume bool, result capabilityport.ConnectorPublication, err error) error {
	switch {
	case resume && err != nil && kernel.Marked(err):
		return err
	case resume && err != nil:
		return classify(err)
	case resume:
		return failure()
	case result.OriginalPublished:
		return unconfirmed(err)
	}
	return publicationUnknown(err)
}

// unconfirmed marks a failure that follows an acknowledged or possibly
// committed publication as unknown, whatever class its cause has.
func unconfirmed(cause error) error {
	return connector.Unconfirmed(cause)
}

func (c *Capability) publish(ctx context.Context, resume bool) error {
	if c == nil {
		return failure()
	}
	c.gate.Lock()
	if c.phase != pending {
		c.gate.Unlock()
		return failure()
	}
	if ctx.Err() != nil {
		c.phase = unavailable
		c.gate.Unlock()
		return failure()
	}
	if err := c.guarded(ctx, func() error { return nil }); err != nil {
		c.gate.Unlock()
		return err
	}
	c.phase = publishing
	input := cloneLaunch(c.launch)
	c.gate.Unlock()
	var result capabilityport.ConnectorPublication
	var err error
	if resume {
		result, err = c.journal.ResumeConnector(ctx, input)
	} else {
		result, err = c.journal.PublishConnector(ctx, input)
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.phase != publishing {
		// A concurrent withdrawal fenced this owner while the journal call ran.
		if resume {
			return failure()
		}
		return journalFailure(false, result, err)
	}
	// A resumed participant keeps its original admission expiry; time is not
	// part of the seal and execution reissues it from current approval.
	known := resume && !result.OriginalPublished || !resume && result.OriginalPublished && result.Participant.Grant.ExpiresAt.Equal(c.ceiling.Participant.Grant.ExpiresAt)
	if err != nil || ctx.Err() != nil || !known || result.Revision == 0 || !authority.SameParticipantCeiling(result.Participant, c.ceiling.Participant) || !authority.SameApprovalPolicy(result.Approval, c.ceiling.Approval) {
		c.phase = unavailable
		return journalFailure(resume, result, err)
	}
	if err = c.guarded(ctx, func() error { c.phase = active; return nil }); err != nil {
		if resume {
			return err
		}
		// The original publication was acknowledged; a later fence cannot undo it.
		return unconfirmed(err)
	}
	// Retain only the known original publication (or resume readback)
	// acknowledgement. A later negative currentness check cannot erase it or
	// reactivate this owner.
	c.publicationConfirmed = true
	return nil
}
