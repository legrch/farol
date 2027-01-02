package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

// Exchange sends exactly one already-bounded command and returns one typed reply.
// Implementations must honor ctx cancellation and DeadlineMillis, bound encoded
// bytes before decoding, and never retry unknown/refused work. Any error returns
// nil Reply.
type Exchange interface {
	Exchange(context.Context, browser.Command) (browser.Reply, error)
}

// Handout is one encoded command as the page is given it, once.
type Handout struct {
	// ID names the command, and nothing else ever has it.
	ID   string
	Kind string
	Body []byte
}

// Mailbox is the other side of an Exchange: the desktop that drives the page takes
// the commands from it and brings their replies.
type Mailbox interface {
	// FindNext waits for one command until the deadline, in milliseconds of the wall
	// clock. It is nil without an error when none came.
	FindNext(ctx context.Context, deadlineMillis uint64) (*Handout, error)
	// Complete brings the one reply to a command that was handed out. The command
	// is spent before the reply is read, so no other reply can correct this one.
	Complete(CompleteParams) error
	// Discard spends the handed out command that an unreadable reply names. It
	// reports whether there was such a command.
	Discard(id string) bool
	// Disconnect is the end of the pipe to the desktop. It cannot be reversed.
	Disconnect()
}

type CompleteParams struct {
	ID   string
	Kind string
	Body []byte
}
