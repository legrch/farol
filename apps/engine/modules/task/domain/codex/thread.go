package codex

import "github.com/legrch/farol/apps/engine/modules/task/domain/task"

// SelectedThread is one provider observation of the sealed selection.
type SelectedThread struct {
	Binding                                task.Binding
	Reference                              task.Reference
	Lifecycle                              task.Lifecycle
	Text, Source, Snapshot, ResultEvidence string
	Retained                               bool
}
