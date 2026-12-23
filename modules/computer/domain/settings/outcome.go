package settings

// MarkUnknown records a file effect that may have happened. It withdraws the
// verification; the mark it sets stays until the owner's next verification or
// folder or machine choice. No rule repeats the effect.
func MarkUnknown(state State, workspaceID string) (Delta, error) {
	if find(state.Computer, workspaceID) == nil {
		return Delta{}, FolderMissing
	}
	next := revise(state)
	next.Step = changedAuthority(next.Step, "Inspect the selected file, then verify workspace access again.")
	next.Step.OutcomeUnknown = true
	return settle(state, next), nil
}
