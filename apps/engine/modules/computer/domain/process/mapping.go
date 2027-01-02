package process

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// TerminalAudit is a bounded, output-free observation of the original process.
// It carries no admission, replay, or current-owner authority.
type TerminalAudit struct {
	// Client started the process.
	Client            identity.Client
	Mode              string
	OperationID       string
	BuildID           string
	RuntimeID         string
	ExitCode          *int
	ExitSignal        int
	RootWaited        bool
	OutputDrained     bool
	GroupCleanup      Cleanup
	DescendantCleanup Cleanup
	TimedOut          bool
	AuthorityLost     bool
}

// ProjectTerminalAudit uses only a validated original terminal result. It never
// includes the command, workspace path, stdin, stdout, stderr, or binding data.
// The caller remains responsible for transport ownership and durable recording.
func ProjectTerminalAudit(result Completion) (TerminalAudit, bool) {
	if !result.Valid() {
		return TerminalAudit{}, false
	}
	o := result.Observation
	var code *int
	if o.ExitCode != nil {
		value := *o.ExitCode
		code = &value
	}
	mode := "workspace"
	if result.Intent.Seal.Full {
		mode = "full"
	}
	return TerminalAudit{
		Client:            result.Scope.Host.Client,
		Mode:              mode,
		OperationID:       result.Intent.OperationID,
		BuildID:           result.Scope.Host.BuildID,
		RuntimeID:         result.Scope.Host.RuntimeID,
		ExitCode:          code,
		ExitSignal:        o.ExitSignal,
		RootWaited:        o.Waited,
		OutputDrained:     o.OutputDrained,
		GroupCleanup:      o.GroupCleanup,
		DescendantCleanup: o.DescendantCleanup,
		TimedOut:          o.TimedOut,
		AuthorityLost:     o.AuthorityLost,
	}, true
}
