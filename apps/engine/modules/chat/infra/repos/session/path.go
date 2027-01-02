package session

import (
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const leaseKeyInvalid = document.Code("CONTEXT_ADMISSION_LEASE_KEY_INVALID")

// Layout is where the records of a context store live under its root.
type Layout struct {
	Root string
}

// Tasks holds one directory for each binding key.
func (l Layout) Tasks() string {
	return filepath.Join(l.Root, "tasks")
}

func (l Layout) Task(b session.Binding) string {
	return filepath.Join(l.Tasks(), document.BindingKey(b))
}

func (l Layout) Session(b session.Binding) string {
	return filepath.Join(l.Task(b), "session.json")
}

func (l Layout) Retirement(b session.Binding) string {
	return filepath.Join(l.Task(b), "retirement.json")
}

func (l Layout) Completion(b session.Binding, operationID string) string {
	return filepath.Join(l.Task(b), "completion-"+document.CheckpointKey(operationID)+".json")
}

func (l Layout) Epochs(b session.Binding) string {
	return filepath.Join(l.Task(b), "admissions", "epochs")
}

func (l Layout) Boundaries(b session.Binding) string {
	return filepath.Join(l.Task(b), "admissions", "boundaries")
}

func (l Layout) Checkpoints(b session.Binding) string {
	return filepath.Join(l.Task(b), "checkpoints")
}

func (l Layout) Originals(b session.Binding) string {
	return filepath.Join(l.Task(b), "sources")
}

func (l Layout) Summaries(b session.Binding) string {
	return filepath.Join(l.Task(b), "summaries")
}

func (l Layout) Attempts(b session.Binding) string {
	return attemptsIn(l.Task(b))
}

// attemptsIn is where a task directory keeps its summary requests.
func attemptsIn(task string) string {
	return filepath.Join(task, "summary-attempts")
}

// Keyed is a checkpoint, original, summary or attempt in its directory.
func Keyed(directory, id string) string {
	return filepath.Join(directory, document.CheckpointKey(id)+".json")
}

func (l Layout) Publication(b session.Binding, operationID string) string {
	return filepath.Join(l.Checkpoints(b), "publication-"+document.CheckpointKey(operationID)+".json")
}

// Lease is the admission lock of a session, by its key.
func (l Layout) Lease(sessionKey string) (string, error) {
	if !digest.Valid(sessionKey) {
		return "", leaseKeyInvalid
	}
	return filepath.Join(l.Tasks(), sessionKey, "admission.lock"), nil
}
