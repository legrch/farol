// Package admission is the rules of a change of the Computer's authority: which
// owner command changes it, what refuses one while the connector holds it, and
// how a change of the folders gets past a running connector. It is data and
// pure decisions.
//
// A running connector carries the authority into ChatGPT, so nothing that
// changes it, nor a re-verification, which rebinds it, runs until the connector
// is stopped: stop first, then revoke.
package admission

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Command is the kind of an owner command, as the desktop names it.
type Command string

// The commands a decision of this package names by itself.
const (
	Configure Command = "connector.configure"
	Present   Command = "chatgpt.present-browser"
)

// Rule is what one command is to the authority.
type Rule struct {
	// Connector: refused while the connector runs or starts.
	Connector bool
	// Drained: a change of the folders that may stop the connector itself.
	Drained bool
}

var (
	free    = Rule{}
	stopped = Rule{Connector: true}
	drained = Rule{Connector: true, Drained: true}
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
	"host.configure-codex-tasks":            stopped,
	"host.clear-codex-tasks":                stopped,
	"host.remove-codex":                     stopped,
	"connector.select-client":               free,
	"connector.discover-client":             free,
	"connector.select-discovered-client":    free,
	Configure:                               free,
	"connector.save-and-connect":            free,
	"connector.start":                       free,
	"connector.repair":                      free,
	"connector.stop":                        free,
	"connector.check-health":                free,
	"connector.test-connection":             free,
	"connector.select-chatgpt-app":          free,
	"chatgpt.prepare-attachment-task":       free,
	"chatgpt.recover-task-result":           free,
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
	"computer.rename":                       stopped,
	"computer.choose-workspace":             free,
	"computer.add-workspace":                drained,
	"computer.remove-workspace":             drained,
	"computer.update-exclusions":            stopped,
	"computer.update-access":                drained,
	"computer.update-git-history":           stopped,
	"computer.update-commands":              drained,
	"computer.update-file-policy":           drained,
	"computer.keep-settings":                stopped,
	"computer.check-folder":                 free,
	"computer.verify-workspace":             stopped,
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
	"model.rollback":                        free,
}

// Of is the rule of a command; false for a command there is not.
func Of(command Command) (Rule, bool) {
	rule, known := rules[command]
	return rule, known
}

// applied is, for each command that changes the authority through one change of
// the settings, the kinds of change that may be it. A check of a Codex is none of
// them: the settings' owner makes its change from what was found. Nor is the Task
// route: its one writer proves it first and is admitted by the rule of its command.
var applied = map[Command][]string{
	"host.clear-codex-tasks":      {"clearCodexRoute"},
	"host.remove-codex":           {"clearCodexHost"},
	"computer.rename":             {"rename"},
	"computer.remove-workspace":   {"remove"},
	"computer.update-exclusions":  {"exclude"},
	"computer.update-access":      {"access"},
	"computer.update-git-history": {"history"},
	"computer.update-commands":    {"commands"},
	"computer.update-file-policy": {"policy"},
	"computer.keep-settings":      {"keep"},
}

// The commands whose change is made by the owner of the folders. VerifyFolder
// claims the connector's slot itself, as a check does.
const (
	AddFolder    Command = "computer.add-workspace"
	VerifyFolder Command = "computer.verify-workspace"
)

// The commands that have a Codex checked: what the owner picked, what a search
// offered him and the saved one.
const (
	SelectCodex   Command = "host.select-codex"
	SelectOffered Command = "host.select-discovered-codex"
	VerifyCodex   Command = "host.verify-codex"
)

// Applies reports a change of the settings of that kind as the change of the
// command. No other command is one change of the settings.
func Applies(command Command, change string) bool {
	return slices.Contains(applied[command], change)
}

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

// WithdrawsCommands selects the reduction-only writer. Only that writer can
// decide whether the request still lowers the saved choice.
func WithdrawsCommands(commands, previous string) bool {
	choice := authority.Commands(commands)
	return choice == authority.NoCommands || choice.Reduces(authority.Commands(previous))
}

// Revokes reports a command that takes a folder, or the writing in one, away.
// The access is the one it asks for. What only checks the connection may not
// lock the owner out of it.
func Revokes(command Command, access string) bool {
	return command == "computer.remove-workspace" || command == "computer.update-access" && access == "read"
}

// Reduces selects the changes allowed to proceed without a confirmed stop.
// A command ceiling classified earlier is enforced again at the write.
func Reduces(kind Command, command *document.Object, reduceCommands bool) bool {
	return reduceCommands || Revokes(kind, command.Text("access")) ||
		kind == "computer.update-commands" && command.Text("commands") == "none" ||
		kind == "computer.update-git-history" && command.Get("approved") == false ||
		kind == "host.remove-codex"
}

// Changes reports a command that changes what the Computer authorizes: it holds
// the authority from its admission through its end.
func (r Rule) Changes() bool { return r.Connector }

// Facts is who holds the authority when a command asks for it.
type Facts struct {
	// ConnectorRunning: the connector runs, or a task of it is under way.
	ConnectorRunning bool
	// Drainable: no task of the connector is under way, a start included, so a
	// change of the folders may stop it itself.
	Drainable bool
}

// The refusals of the admission, as the desktop has always spelled them.
const ConnectorStop = "CONNECTOR_STOP_REQUIRED"

// Refusal is why a command is not admitted, empty where it is.
func (r Rule) Refusal(facts Facts) string {
	if facts.ConnectorRunning && r.Connector && !(facts.Drainable && r.Drained) {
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
