package journal

// StopClosure is positive evidence supplied by the original native owners.
// Go composition also checks ClosureOperationID/Digest against its own retained
// connector-close receipt, not just a desktop's claim that the process stopped.
type StopClosure struct {
	EffectID            string
	BackendGeneration   string
	RuntimeID           string
	LifecycleID         string
	StopRevision        string
	PreparationRevision string
	ClosureOperationID  string
	ClosureDigest       string
}

// StopSettingsPlan precedes the sole writer's conditional publication. A
// matching later document does not supply its original acknowledgement.
type StopSettingsPlan struct {
	EffectID            string
	ExpectedRevision    string
	ExpectedDigest      string
	NextRevision        string
	NextDigest          string
	ComputerGeneration  string
	ConnectorGeneration string
	ConsentDigest       string
}

type StopSettingsReceipt struct {
	EffectID            string
	Revision            string
	DocumentDigest      string
	ComputerGeneration  string
	ConnectorGeneration string
	ConsentDigest       string
}

type StopCleanupReceipt struct {
	EffectID          string
	BackendGeneration string
	RuntimeID         string
	Digest            string
}
