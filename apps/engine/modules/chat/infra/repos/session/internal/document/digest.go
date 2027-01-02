package document

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Digest is the SHA-256 of a value as JSON.stringify spells it.
func Digest(value any) string {
	return digest.Of(session.Encode(value))
}

// BindingKey names a task directory. The provider selection is not part of it.
func BindingKey(binding session.Binding) string {
	return Digest([]any{binding.OwnerID, binding.TaskID, binding.HostThreadID, binding.SessionID})
}

// BoundaryKey names the admission of one source boundary.
func BoundaryKey(source session.Source, boundary string) string {
	return Digest([]any{string(source), boundary})
}

// CheckpointKey names a record by a checkpoint or operation id.
func CheckpointKey(id string) string {
	return Digest([]any{id})
}
