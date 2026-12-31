package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain"

// What the folder step says while Farol checks an unknown file effect. The
// delivery slot recognizes the withdrawal by these words.
const checkingNeeds = "Farol is checking folder access."

// MarkUnknown records a file effect that may have happened. It withdraws the
// verification; the mark it sets stays until the next verification, which the
// desktop runs itself, or a folder or machine choice. No rule repeats the
// effect. The mark takes Shell away, so where a folder had it the approval
// changes and its generation moves: a store refuses another approval under the
// same one.
func MarkUnknown(state State, workspaceID string) (Delta, error) {
	if state.Folder(workspaceID) == nil {
		return Delta{}, domain.ErrFolderMissing
	}
	next := revise(state)
	next.Step = changedAuthority(next.Step, checkingNeeds)
	next.Step.OutcomeUnknown = true
	return settle(state, advance(state, next)), nil
}
