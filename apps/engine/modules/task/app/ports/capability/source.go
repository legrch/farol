package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

// TaskSourceModelSelection is the complete saved model binding, never authority.
type TaskSourceModelSelection struct {
	Harness, ModelAlias, Model, ConfigSHA256 string
	Effort                                   *string
}

type TaskSourceModelResolution struct {
	Status    string
	Selection *TaskSourceModelSelection
}

// TaskSourceModelResolver explicitly selects Codex using the existing policy
// owner. It performs no IO, retains no input and is concurrency safe. Trusted
// composition supplies non-panicking adapters, never typed nil pointers.
type TaskSourceModelResolver interface {
	ResolveTaskSourceModel(context.Context, []byte) (TaskSourceModelResolution, error)
}

// TaskPublicationSources derives the source and the exact read of one saved
// snapshot at one moment. Neither, without an error, is an absent source. Only
// the facts are asked for: what was measured is no part of the answer.
type TaskPublicationSources interface {
	Source(ctx context.Context, snapshot []byte, nowMillis int64) (*peer.TaskPublicationSource, *peer.TaskPublicationRead, error)
}

// TaskPublicationJoin gives what one publication carries for Task: its facts
// joined under the grant of the approval published with them. Nil facts carry
// nothing.
type TaskPublicationJoin interface {
	Joined(ctx context.Context, facts *peer.TaskPublicationFacts, grant peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error)
}
