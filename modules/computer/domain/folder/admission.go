package folder

// Admission is the refusal of a command that rebinds a folder while something
// holds the approval it replaces: empty when it may go on. A running Agent is
// named before a running connector.
func Admission(agent, connector bool) string {
	switch {
	case agent:
		return CodeAgent
	case connector:
		return CodeConnector
	}
	return ""
}
