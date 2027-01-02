package claude

type Phase string

const (
	Off         Phase = "off"
	Starting    Phase = "starting"
	Ready       Phase = "ready"
	Stopping    Phase = "stopping"
	Unavailable Phase = "unavailable"
)

const (
	CodeCommandStopUnconfirmed = "CLAUDE_COMMAND_STOP_UNCONFIRMED"
	CodeStartUnknown           = "CLAUDE_START_UNKNOWN"
	CodeStartFailed            = "CLAUDE_START_FAILED"
)

type State struct {
	Generation          uint64
	Phase               Phase
	Commands            bool
	CommandsUnconfirmed bool
	Code                string
}

// Next advances the observation only when something visible changes.
func (s State) Next(next State) State {
	next.Generation = s.Generation
	if next != s {
		next.Generation++
	}
	return next
}
