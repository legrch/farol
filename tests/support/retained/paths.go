package retained

import (
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// kept is where the context store under root keeps a record of an operation.
func kept(root, kind string, binding session.Binding, operationID string) string {
	key := func(value ...any) string { return digest.Of(session.Encode(value)) }
	task := key(binding.OwnerID, binding.TaskID, binding.HostThreadID, binding.SessionID)
	return filepath.Join(root, "tasks", task, kind, key(operationID)+".json")
}

// OriginalPath is the file of the original history of an operation.
func OriginalPath(root string, binding session.Binding, operationID string) string {
	return kept(root, "sources", binding, operationID)
}

// SummaryPath is the file of the kept content of an operation.
func SummaryPath(root string, binding session.Binding, operationID string) string {
	return kept(root, "summaries", binding, operationID)
}

// AttemptPath is the file of the summary request of an operation.
func AttemptPath(root string, binding session.Binding, operationID string) string {
	return kept(root, "summary-attempts", binding, operationID)
}
