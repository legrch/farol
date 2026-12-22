package connector

// Binding names one connector generation of one runtime in one backend
// lifetime. Every field is an opaque identifier; decimal fields stay text.
type Binding struct {
	BuildID             string
	ProfileID           string
	BackendGeneration   string
	RuntimeID           string
	ConnectorGeneration string
}

// Endpoint is the exact socket a connector listens on and the token that
// admits it, under its binding.
type Endpoint struct {
	Binding    Binding
	SocketPath string
	Token      string
}

// Execution is the durable participant identity one Open admits.
type Execution struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     string
	ParticipantID string
	TurnID        string
	Generation    string
}

// Publication is the acknowledged authority publication one connector
// generation is bound to. Every field is compared exactly.
type Publication struct {
	Fence              string
	StoreRevision      string
	SettingsRevision   string
	Generation         string
	ApprovalDigest     string
	PublishOperationID string
}

// CodexRoot is a Computer-owned copy of the path identity of a selected root.
type CodexRoot struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}

// CodexBinding is a Computer-owned copy of the selected provider binding.
type CodexBinding struct {
	Provider     string
	ProfileID    string
	HostID       string
	ProjectID    string
	WorkspaceID  string
	Project      CodexRoot
	Writer       CodexRoot
	ModelAlias   string
	Model        string
	Effort       string
	ConfigDigest string
}

// CodexRead is a Computer-owned copy of the selected provider thread read
// an Open reports. Computer never holds a Task value for it.
type CodexRead struct {
	Binding  CodexBinding
	ThreadID string
	TurnID   string
}

// Opened is everything one successful Open reports about its slot. The
// optional pointers are absent until the owner that sets them has run.
type Opened struct {
	Endpoint             Endpoint
	Execution            Execution
	AdmissionOperationID string
	CodexRead            *CodexRead
	LaunchFile           *string
	LaunchSHA256         *string
}

// Host is an immutable exact host lifetime selected by trusted root. None of
// these values or the execution IDs may come from an MCP request body.
type Host struct {
	ProfileID, BackendGeneration, BuildID, RuntimeID, LaunchDigest string
	ConnectorGeneration                                            uint64
}
