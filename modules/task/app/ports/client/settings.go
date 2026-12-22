package client

type TaskCurrentSettingsFacts struct {
	Status      string
	Tasks       []byte
	NativeHosts TaskCurrentNativeHosts
	Computer    TaskCurrentComputer
	Setup       TaskCurrentSetup
}

type TaskCurrentNativeHosts struct {
	Generation  string
	Route, Host map[string]any
}

type TaskCurrentComputer struct {
	ComputerID, Generation string
	Workspaces             []TaskCurrentWorkspace
}

type TaskCurrentWorkspace struct {
	WorkspaceID, Root, Access string
	RootIdentity, GitMetadata any
	ExcludedPaths             []string
	GitHistoryApproved        *bool
}

type TaskCurrentSetup struct {
	Verified       any
	Reachable      string
	OutcomeUnknown bool
}

// TaskCurrentSettingsDecoder strictly validates the closed snapshot envelope
// and relevant typed facts. It rejects duplicate keys, malformed Unicode,
// trailing values, depth >128, >65536 decoded values and inputs >1MiB. It
// performs no IO, is concurrency safe, retains no input and returns caller-owned
// values. Trusted composition supplies a non-panicking adapter, never typed nil.
type TaskCurrentSettingsDecoder interface {
	Decode([]byte) (TaskCurrentSettingsFacts, error)
}
