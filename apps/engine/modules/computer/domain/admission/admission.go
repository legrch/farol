// Package admission is the rules of a change of the Computer's authority: which
// owner command changes it, what refuses one while an Agent or the connector
// holds it, and how a change of the folders gets past a running connector. It
// is data and pure decisions.
//
// A running Agent holds a snapshot of the authority for its whole task, so
// nothing that changes it, nor a re-verification, which rebinds it, runs until
// the owner stops the Agent from its task: stop first, then revoke. A running
// connector carries the same authority into ChatGPT and is stopped for the same
// reason.
package admission

import "slices"

// Command is the kind of an owner command, as the desktop names it.
type Command string

// The commands a decision of this package names by itself.
const (
	Configure Command = "connector.configure"
	Present   Command = "chatgpt.present-browser"
)

// Rule is what one command is to the authority.
type Rule struct {
	// Agent: refused while an Agent task runs.
	Agent bool
	// Connector: refused while the connector runs or starts.
	Connector bool
	// Drained: a change of the folders that may stop the connector itself.
	Drained bool
}

var (
	free    = Rule{}
	stopped = Rule{Connector: true}
	guarded = Rule{Agent: true, Connector: true}
	drained = Rule{Agent: true, Connector: true, Drained: true}
)

// rules is every owner command there is.
var rules = map[Command]Rule{
	"general.update":                        free,
	"chatgpt.open-sign-in":                  free,
	"chatgpt.open-browser":                  free,
	Present:                                 free,
	"chatgpt.observe-sign-in":               free,
	"chatgpt.toggle-sidebar":                free,
	"onboarding.open-help":                  free,
	"chatgpt.verify":                        free,
	"chatgpt.sign-in-return":                free,
	"chatgpt.verification-return":           free,
	"chatgpt.reset-conversation":            free,
	"support.export":                        free,
	"host.select-codex":                     stopped,
	"host.discover-codex":                   free,
	"host.select-discovered-codex":          stopped,
	"host.verify-codex":                     stopped,
	"host.refresh-codex-task-models":        free,
	"host.configure-codex-tasks":            guarded,
	"host.clear-codex-tasks":                guarded,
	"host.remove-codex":                     stopped,
	"host.run-codex-smoke":                  free,
	"host.run-codex-agent-check":            free,
	"host.run-route-b-check":                free,
	"connector.select-client":               free,
	"connector.discover-client":             free,
	"connector.select-discovered-client":    free,
	Configure:                               free,
	"connector.save-and-connect":            free,
	"connector.start":                       free,
	"connector.repair":                      free,
	"connector.stop":                        free,
	"connector.check-attachment":            free,
	"connector.check-health":                free,
	"connector.verify-app":                  free,
	"connector.test-connection":             free,
	"connector.verify-separate-app":         free,
	"connector.select-chatgpt-app":          free,
	"chatgpt.prepare-attachment-task":       free,
	"chatgpt.recover-task-result":           free,
	"chatgpt.run-deep-test":                 free,
	"chatgpt.deep-test-status":              free,
	"chatgpt.ack-deep-test":                 free,
	"chatgpt.inspect-chat-account":          free,
	"chatgpt.start-conversation":            free,
	"chatgpt.ack-task-result":               free,
	"chatgpt.submit-attachment-task":        free,
	"chatgpt.cancel-attachment-task":        free,
	"chatgpt.prepare-readonly-task":         free,
	"chatgpt.submit-readonly-task":          free,
	"chatgpt.observe-readonly-conversation": free,
	"chatgpt.ack-readonly-conversation":     free,
	"chatgpt.follow-readonly-conversation":  free,
	"chatgpt.inspect-readonly-account":      free,
	"chatgpt.approve-readonly-account":      free,
	"chatgpt.cancel-readonly-task":          free,
	"computer.rename":                       guarded,
	"computer.choose-workspace":             free,
	"computer.add-workspace":                drained,
	"computer.remove-workspace":             drained,
	"computer.update-exclusions":            guarded,
	"computer.update-access":                drained,
	"computer.update-git-history":           guarded,
	"computer.update-commands":              drained,
	"computer.update-file-policy":           drained,
	"computer.keep-settings":                stopped,
	"computer.check-folder":                 free,
	"computer.verify-workspace":             guarded,
	"computer.list-workspace":               free,
	"computer.search-workspace":             free,
	"computer.run-git-status":               free,
	"computer.run-git-head":                 free,
	"computer.prepare-workspace-edit":       free,
	"computer.apply-workspace-edit":         free,
	"computer.cancel-workspace-edit":        free,
	"computer.observe-workspace-edit":       free,
	"computer.ack-workspace-edit":           free,
	"setup.progress":                        free,
	"model.status":                          free,
	"model.preview":                         free,
	"model.apply":                           free,
	"model.rollback":                        free,
	"model.rotate-token":                    free,
}

// Of is the rule of a command; false for a command there is not.
func Of(command Command) (Rule, bool) {
	rule, known := rules[command]
	return rule, known
}

// applied is, for each command that changes the authority through one change of
// the settings, the kinds of change that may be it. The desktop measures a Codex
// host itself, so what it measured is either its record or its failure.
var applied = map[Command][]string{
	"host.select-codex":            {"codexHost", "codexHostFailure"},
	"host.select-discovered-codex": {"codexHost", "codexHostFailure"},
	"host.verify-codex":            {"codexHost", "codexHostFailure"},
	"host.configure-codex-tasks":   {"codexRoute"},
	"host.clear-codex-tasks":       {"clearCodexRoute"},
	"host.remove-codex":            {"clearCodexHost"},
	"computer.rename":              {"rename"},
	"computer.remove-workspace":    {"remove"},
	"computer.update-exclusions":   {"exclude"},
	"computer.update-access":       {"access"},
	"computer.update-git-history":  {"history"},
	"computer.update-commands":     {"commands"},
	"computer.update-file-policy":  {"policy"},
	"computer.keep-settings":       {"keep"},
}

// The commands whose change is made by the owner of the folders. VerifyFolder
// claims the connector's slot itself, as a check does.
const (
	AddFolder    Command = "computer.add-workspace"
	VerifyFolder Command = "computer.verify-workspace"
)

// Applies reports a change of the settings of that kind as the change of the
// command. No other command is one change of the settings.
func Applies(command Command, change string) bool { return slices.Contains(applied[command], change) }

// Applied reports a change of the settings that some command of the authority
// makes: its owner admits it.
func Applied(change string) bool {
	for command := range applied {
		if Applies(command, change) {
			return true
		}
	}
	return false
}

// Reduces reports a command that only takes access away: a folder, the right to
// write in one, the commands, or the chosen Codex.
func Reduces(command Command, access, commands string) bool {
	return Revokes(command, access) || command == "computer.update-commands" && commands == "none" ||
		command == "host.remove-codex"
}

// Revokes reports a command that takes a folder, or the writing in one, away.
// The access is the one it asks for. What only checks the connection may not
// lock the owner out of it.
func Revokes(command Command, access string) bool {
	return command == "computer.remove-workspace" || command == "computer.update-access" && access == "read"
}

// Changes reports a command that changes what the Computer authorizes: it holds
// the authority from its admission through its end.
func (r Rule) Changes() bool { return r.Agent || r.Connector }

// Facts is who holds the authority when a command asks for it.
type Facts struct {
	AgentActive bool
	// ConnectorRunning: the connector runs, or a task of it is under way.
	ConnectorRunning bool
	// Drainable: no task of the connector is under way, a start included, so a
	// change of the folders may stop it itself.
	Drainable bool
}

// The refusals of the admission, as the desktop has always spelled them.
const (
	AgentRunning  = "CODEX_HOST_TASK_IN_PROGRESS"
	ConnectorStop = "CONNECTOR_STOP_REQUIRED"
)

// Refusal is why a command is not admitted, empty where it is. The Agent is
// named first.
func (r Rule) Refusal(facts Facts) string {
	switch {
	case facts.AgentActive && r.Agent:
		return AgentRunning
	case facts.ConnectorRunning && r.Connector && !(facts.Drainable && r.Drained):
		return ConnectorStop
	}
	return ""
}

// Route is how an admitted change of the folders is made.
type Route uint8

const (
	// Unconfirmed: the end of an earlier stop is unknown. A child that is no
	// longer alive cannot settle it.
	Unconfirmed Route = iota + 1
	// Drain: the running connector is stopped by the change itself.
	Drain
	// Stopped: the connector does not run.
	Stopped
)

// Select routes a change of the folders, inside its hold of the authority.
func Select(unconfirmedStop, connectorRunning bool) Route {
	switch {
	case unconfirmedStop:
		return Unconfirmed
	case connectorRunning:
		return Drain
	}
	return Stopped
}
