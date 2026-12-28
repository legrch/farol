package result

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
)

// Archive is an existing-only observation adapter, selected before any owner
// constructor. NewArchive performs no IO and cannot reopen a mutable Native.
// Its responses are stored data; only the caller supplies current read authority.
type Archive struct {
	root  Root
	limit time.Duration
}

// ArchiveOptions bounds what one Archive spends. The zero value is the product's.
type ArchiveOptions struct {
	// Limit ends one list or read that is still working, which then answers
	// Unavailable. Zero or less takes five seconds.
	Limit time.Duration
}

func NewArchive(root Root, options ArchiveOptions) *Archive {
	if options.Limit <= 0 {
		options.Limit = 5 * time.Second
	}
	return &Archive{root: root, limit: options.Limit}
}

func (a *Archive) ListStoredReplies(ctx context.Context, selection store.ArchiveListSelection) (*store.ArchivePage, error) {
	if a == nil || nilContext(ctx) || ctx.Err() != nil || selection.ProfileID != a.root.ProfileID || !opaque.Valid(selection.ProfileID) || !opaque.Valid(selection.OwnerID) || selection.After != "" && !digest.Valid(selection.After) {
		return nil, Invalid
	}
	return a.listArchive(ctx, selection)
}

func (a *Archive) ReadStoredReply(ctx context.Context, selection store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	if a == nil || nilContext(ctx) || ctx.Err() != nil || selection.ProfileID != a.root.ProfileID || !opaque.Valid(selection.ProfileID) || !opaque.Valid(selection.OwnerID) || !digest.Valid(selection.Key) || selection.Digest == ([32]byte{}) {
		return nil, Invalid
	}
	return a.readArchive(ctx, selection)
}

var _ store.StoredReplyArchive = (*Archive)(nil)
