package connector

// CheckRefusal says why a check of the connection may not begin. Its text is the
// code the owner is answered with, and nothing was recorded for the attempt.
type CheckRefusal string

// Error returns the code.
func (r CheckRefusal) Error() string { return string(r) }

const (
	// CheckUnreadable: the settings, or what the connector holds, cannot be read
	// now.
	CheckUnreadable CheckRefusal = "CONNECTION_CHECK_HOST_NOT_READY"
	// CheckUnresolved: an earlier effect has no known outcome.
	CheckUnresolved CheckRefusal = "CONNECTION_CHECK_SETUP_UNRESOLVED"
	// CheckNotSetUp: no tunnel was ever chosen.
	CheckNotSetUp CheckRefusal = "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP"
	// CheckNotRunning: the connection was stopped, or another build or generation
	// left it.
	CheckNotRunning CheckRefusal = "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"
	// CheckAppRequired: the connection runs and no ChatGPT app is chosen for it.
	CheckAppRequired CheckRefusal = "CONNECTOR_APP_TARGET_REQUIRED"
	// CheckOwnerChanged: the connector was proved over another folder.
	CheckOwnerChanged CheckRefusal = "CONNECTION_CHECK_OWNER_CHANGED"
	// CheckChallengeUsed: the connector holds no proof, and the one challenge it
	// was started with was used or is not the one the settings hold. Only a new
	// start makes another.
	CheckChallengeUsed CheckRefusal = "CONNECTION_CHECK_ALREADY_ATTEMPTED"
)

// CheckFacts is what decides whether the connector can carry a check. Whoever
// asks fills it from what it knows, so that each check refuses one state by one
// name.
type CheckFacts struct {
	// Unresolved: a start, a stop, a setup step or an app check has no known
	// outcome.
	Unresolved bool
	// TunnelChosen: the owner chose a tunnel.
	TunnelChosen bool
	// RuntimeCurrent: the saved runtime is ready, and is of this build and of the
	// current generations.
	RuntimeCurrent bool
	// Running: a tunnel client is under way and was not seen to end.
	Running bool
	// AppChosen: the owner chose the ChatGPT app for this tunnel.
	AppChosen bool
}

// SavedCheckFacts is what the settings say of a check of the build buildID. The
// process adds whether it runs, and an effect of its own that is unresolved.
func SavedCheckFacts(settings Settings, buildID string) CheckFacts {
	connector := settings.Connector
	runtime := connector.Runtime
	_, chosen := connector.SelectedApp()
	return CheckFacts{
		Unresolved:   settings.Connect.OutcomeUnknown || connector.AppPending() || connector.runtimeUnknown(),
		TunnelChosen: connector.TunnelID != nil,
		RuntimeCurrent: runtime != nil && runtime.State == RuntimeReady && runtime.BuildID == buildID &&
			runtime.ComputerGeneration == settings.Computer.Generation &&
			runtime.ConnectorGeneration == connector.Generation,
		AppChosen: chosen,
	}
}

// Refusal is the first cause that holds, or nil. The order is what the owner has
// to do first: an unknown outcome never clears by asking again, a connection
// that was never set up is not a stopped one, and the app is chosen last.
func (f CheckFacts) Refusal() error {
	switch {
	case f.Unresolved:
		return CheckUnresolved
	case !f.TunnelChosen:
		return CheckNotSetUp
	case !f.RuntimeCurrent || !f.Running:
		return CheckNotRunning
	case !f.AppChosen:
		return CheckAppRequired
	}
	return nil
}

// CheckFolder is the folder a check of the connection is for, nil where none is
// configured. Stale access to a folder must not block it: without a current
// verification it is the folder verified last while that is configured, else the
// first one. It grants nothing, and no attachment is recorded over such a folder.
func (c Computer) CheckFolder() *string {
	if selection, ok := c.Selection(); ok {
		return selection
	}
	if verified := c.Verification; verified != nil && verified.WorkspaceID != nil && c.holds(verified.WorkspaceID) {
		return verified.WorkspaceID
	}
	return &c.Workspaces[0].WorkspaceID
}

// CheckEvidence is what the running connector can be checked by: the digest of
// the challenge it was started with and, once that was answered, the proof and the
// folder it is over. Spent says that the challenge was used, whatever became of it.
type CheckEvidence struct {
	ChallengeSHA256 string
	Spent, Proved   bool
	WorkspaceID     string
}

// Confirmable is nil, or why no message could be confirmed with the evidence. A
// proof has to be over the folder of the check. Without one the message carries
// the saved challenge, and the connector answers its own alone.
func (s Settings) Confirmable(evidence CheckEvidence) error {
	folder := s.Computer.CheckFolder()
	challenge := s.Connector.Challenge
	switch {
	case evidence.Proved && (folder == nil) != (evidence.WorkspaceID == ""),
		evidence.Proved && folder != nil && *folder != evidence.WorkspaceID:
		return CheckOwnerChanged
	case !evidence.Proved && (evidence.Spent || challenge == nil || challenge.ChallengeSHA256 != evidence.ChallengeSHA256):
		return CheckChallengeUsed
	}
	return nil
}
