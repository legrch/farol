package task

// Release identifies the unresolved start as the owner saw it. Revision is
// the whole journal's, including progress that has not settled the operation.
type Release struct {
	TaskID      string
	OperationID string
	Binding     string
	Revision    uint64
}

// Released belongs to one operation. It says nothing about its outcome.
type Released struct {
	Revision uint64
	At       uint64
}

// Releasable excludes a create without a thread (no turn was requested),
// a proven turn and actions on an existing running turn.
func (t Task) Releasable(action Action, lineage Reference) bool {
	if t.parent != (Parent{}) || t.binding.Provider != Codex || !t.admission.Binding.Valid() || lineage.TurnID != "" {
		return false
	}
	return action == Create && t.run.Lifecycle == Unknown && ID(lineage.ThreadID) ||
		action == Continue && t.run.CanContinue()
}
