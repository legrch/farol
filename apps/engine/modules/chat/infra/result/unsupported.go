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

func withClosedInspection(context.Context, Root, journal.Scope, func(ClosedInspection) error) error {
	return Unavailable
}

func acquireClosedInspection(context.Context, Root, journal.Scope) (*ClosedLease, error) {
	return nil, Unavailable
}

func acquirePreservationInspection(context.Context, Root, journal.Scope, Limits) (*PreservationLease, error) {
	return nil, Unavailable
}

func (*RetiredArchive) ListStoredReplies(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	return nil, Unavailable
}

func (*RetiredArchive) ReadStoredReply(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	return nil, Unavailable
}

func (*Archive) listArchive(context.Context, store.ArchiveListSelection) (*store.ArchivePage, error) {
	return nil, Unavailable
}

func (*Archive) readArchive(context.Context, store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	return nil, Unavailable
}
