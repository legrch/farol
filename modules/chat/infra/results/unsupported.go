//go:build !darwin && !linux

package results

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
)

func NewNative(ctx, lifetime context.Context, root Root, scope port.JournalScope, limits Limits, mode string) (*Native, error) {
	if !validResultComposition(ctx, lifetime, root, scope, limits, mode) {
		return nil, Invalid
	}
	return nil, Unavailable
}

func withClosedInspection(context.Context, Root, port.JournalScope, func(ClosedInspection) error) error {
	return Unavailable
}

func acquireClosedInspection(context.Context, Root, port.JournalScope) (*ClosedLease, error) {
	return nil, Unavailable
}

func acquirePreservationInspection(context.Context, Root, port.JournalScope, Limits) (*PreservationLease, error) {
	return nil, Unavailable
}

func (*RetiredArchive) ListStoredReplies(context.Context, port.ArchiveListSelection) (*port.ArchivePage, error) {
	return nil, Unavailable
}

func (*RetiredArchive) ReadStoredReply(context.Context, port.ArchiveReadSelection) (*port.ArchivedReply, error) {
	return nil, Unavailable
}

func (*Archive) listArchive(context.Context, port.ArchiveListSelection) (*port.ArchivePage, error) {
	return nil, Unavailable
}

func (*Archive) readArchive(context.Context, port.ArchiveReadSelection) (*port.ArchivedReply, error) {
	return nil, Unavailable
}
