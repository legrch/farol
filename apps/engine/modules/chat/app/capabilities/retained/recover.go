package retained

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Recover reads the record, once for this run; a repeat answers what is known
// by then. It is asked after the ledger recovered. It writes in two cases: a
// record that no run could use is set aside, and where the shared operation is
// unsettled and the record does not name it, the app ended between that task and
// its record, so the older conversation is not the current one and the record is
// saved unresolved. A record that could not be read just now or set aside, or a
// ledger that cannot be read, fails with why and leaves the profile knowing
// nothing. A start that fails after it set the record aside has written that
// much, whatever the kind of its failure says; the file keeps its untold name.
//
// Once an answer has said that a record was set aside, the desktop asks again
// when the window has it, and that repeat keeps that the owner was told. Until
// then the next run says it again.
func (c *Capability) Recover(ctx context.Context, fixtureOrigin string) (*capabilityport.SavedRecovery, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if !c.recovered {
		c.recovered, c.fixtureOrigin = true, fixtureOrigin
		if err := c.start(ctx); err != nil {
			if c.setAside {
				c.parts.Log.Println("saved conversation: the start failed after the record was set aside:", err)
			}
			return nil, err
		}
	} else if c.said && !c.noticeClosed {
		c.noticeClosed = c.parts.Records.MarkConversationTold(ctx) != repoport.SavedConversationRefused
	}
	c.said = c.setAside
	return &capabilityport.SavedRecovery{
		Known:    c.known(),
		Address:  c.saved.Address(),
		SetAside: c.setAside,
	}, nil
}

// start takes in the record, what a task left beside it and what an earlier run
// set aside and told nobody. The gate is held.
func (c *Capability) start(ctx context.Context) error {
	if err := c.load(ctx); err != nil {
		return err
	}
	if err := c.caughtUp(ctx); err != nil {
		return err
	}
	if !c.setAside {
		// Not knowing is not worth the start: the file stays either way.
		untold, err := c.parts.Records.HasUntoldConversation(ctx)
		if err != nil {
			c.parts.Log.Println("saved conversation: what was set aside was not listed:", err)
		}
		c.setAside = untold
	}
	return nil
}

// load keeps a usable record or sets aside a permanently unusable one.
// A transient read failure leaves the file in place. The gate is held.
func (c *Capability) load(ctx context.Context) error {
	record, err := c.parts.Records.FindSavedConversation(ctx)
	if err == nil {
		c.saved = conversation.Recover(record, c.fixtureOrigin)
		if c.saved.Available {
			return nil
		}
		err = repoport.ErrSavedConversationCorrupt
	}
	c.parts.Log.Println("saved conversation: not read:", err)
	if !errors.Is(err, repoport.ErrSavedConversationCorrupt) && !errors.Is(err, repoport.ErrSavedConversationUnsafe) {
		return unread(err)
	}
	switch c.parts.Records.SetAsideConversation(ctx) {
	case repoport.SavedConversationWritten:
		c.parts.Log.Println("saved conversation: the record was set aside")
		c.setAside = true
		c.saved = conversation.Saved{Available: true}
		return nil
	case repoport.SavedConversationRefused:
		return unread(err)
	}
	return errUnconfirmed
}

func (c *Capability) caughtUp(ctx context.Context) error {
	stored, err := c.parts.Shared.FindRecord(ctx)
	var held operation.Record
	if stored != nil {
		held = *stored
	}
	if err != nil {
		c.parts.Log.Println("saved conversation: the shared operation was not read:", err)
		c.saved = conversation.Saved{}
		return ErrUnavailable
	}
	if !c.saved.Missed(held, stored != nil) {
		return nil
	}
	return c.keep(ctx, held.ID, nil)
}

var (
	// errUnsafe and errCorrupt: the stored record is refused as it is, and the
	// file stays.
	errUnsafe  = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_UNSAFE")
	errCorrupt = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_CORRUPT")
)

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repoport.ErrSavedConversationUnsafe):
		return errUnsafe
	case errors.Is(err, repoport.ErrSavedConversationCorrupt):
		return errCorrupt
	}
	return ErrUnavailable
}
