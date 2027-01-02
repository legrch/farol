package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

type TaskSourceModelResolution struct {
	Status    string
	Selection *source.Selection
}

// TaskSourceModelResolver explicitly selects Codex using the existing policy
// owner. It performs no IO, retains no input and is concurrency safe. Trusted
// composition supplies non-panicking adapters, never typed nil pointers.
type TaskSourceModelResolver interface {
	ResolveTaskSourceModel(context.Context, []byte) (TaskSourceModelResolution, error)
}

// TaskPublicationSources derives the source of one saved snapshot at one moment.
// None, without an error, is an absent source. Only the facts are asked for:
// what was measured is no part of the answer.
type TaskPublicationSources interface {
	FindSource(context.Context, FindSourceParams) (*publication.Source, error)
}

type FindSourceParams struct {
	Snapshot    []byte
	NowMillis   int64
	JournalOnly bool
}

// TaskPublicationJoin gives what one publication carries for Task: its facts
// joined under the grant of the approval published with them. Nil facts carry
// nothing.
type TaskPublicationJoin interface {
	FindPublication(context.Context, FindPublicationParams) (*publication.Publication, error)
}

type FindPublicationParams struct {
	Facts *publication.Facts
	Grant publication.Grant
}
