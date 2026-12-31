package session

// FenceStatus says whether the fence now follows the store.
type FenceStatus string

const (
	FenceReconciled FenceStatus = "reconciled"
	FenceKept       FenceStatus = "kept"
	// No fence record stood, and the store was not read.
	FenceUntouched FenceStatus = "untouched"
)

// Fence says what the recovery concluded. Unresolved counts the fences of a
// reconciled start. Held says of an unreconciled fence whether the sentinel
// could be raised; when not, nothing holds the connector closed.
type Fence struct {
	Status     FenceStatus
	Code       string
	Unresolved int
	Held       bool
}

// Lowers says whether fence records may come down again. A start that kept the
// fence as it was may not have raised every missing record. Without the
// sentinel, those that stand are then all that sends the next launch into the
// store.
func (f Fence) Lowers() bool {
	return f.Status != FenceKept || f.Held
}
