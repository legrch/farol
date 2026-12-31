//go:build !darwin && !linux

package result

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func NewNative(ctx, lifetime context.Context, root Root, scope journal.Scope, limits Limits, mode string) (*Native, error) {
	if !validResultComposition(ctx, lifetime, root, scope, limits, mode) {
		return nil, Invalid
	}
	return nil, Unavailable
}

func (*RetiredArchive) ListStoredReplies(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	return nil, Unavailable
}

func (*RetiredArchive) ReadStoredReply(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	return nil, Unavailable
}

func (*Archive) observeArchive(context.Context, string, func(store.ArchiveSummary) error) (bool, error) {
	return false, Unavailable
}

func (*Archive) readArchive(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	return nil, Unavailable
}
