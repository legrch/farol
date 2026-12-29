package connector

// StartIntent names the reason for one start. The zero value is the owner's
// ordinary start. A key change already holds both admissions and owns the row.
// A folder change starts on Farol's behalf but follows the owner's Stop rules.
type StartIntent uint8

const (
	StartByOwner StartIntent = iota
	RepairByOwner
	StartWithKey
	RepairWithKey
	StartAfterChange
	// The connection port also permits a repair during a folder change.
	RepairAfterChange
	ResumeAtLaunch
	RepairAtLaunch
	RecoverAfterLoss
)

// Requestable excludes recovery, which needs the binding of the lost
// session and can begin only after its own confirmed stop.
func (i StartIntent) Requestable() bool {
	return i <= RepairAtLaunch
}

// Repairs ends the current session even if its client is still running.
func (i StartIntent) Repairs() bool {
	return i == RepairByOwner || i == RepairWithKey || i == RepairAfterChange || i == RepairAtLaunch
}

// Reserved means the key change takes the reservation, slot and log row.
func (i StartIntent) Reserved() bool {
	return i == StartWithKey || i == RepairWithKey
}

// Resumes restores the saved runtime when the app launches.
func (i StartIntent) Resumes() bool {
	return i == ResumeAtLaunch || i == RepairAtLaunch
}

// Automatic starts cannot decide the fate of an unfinished Stop.
func (i StartIntent) Automatic() bool {
	return i.Resumes() || i == RecoverAfterLoss
}

// ByFarol identifies who asked for the operation in the log.
func (i StartIntent) ByFarol() bool {
	return i.Automatic() || i == StartAfterChange || i == RepairAfterChange
}
