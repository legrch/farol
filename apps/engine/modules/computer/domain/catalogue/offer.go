package catalogue

import (
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// What an engine that offers an unusable set of methods is refused with. None
// of its tools is served then: a part of a set would leave an effect that
// cannot be looked back at.
var (
	ErrMutations = failure.New(failure.Refused, "connector_mutation_capabilities_invalid")
	ErrProcesses = failure.New(failure.Refused, "connector_process_capabilities_invalid")
	ErrCodex     = failure.New(failure.Refused, "selected_codex_read_selection_invalid")
	ErrTasks     = failure.New(failure.Refused, "TASK_CAPABILITY_UNAVAILABLE")
	// errGeneration refuses a launch without a connector generation for an
	// engine that offers changes or commands.
	errGeneration = failure.New(failure.Refused, "invalid_connector_generation")
)

const selectedRead = "task.codex.selected.read"

var (
	mutations  = []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"}
	jobs       = []string{"computer.process.list", "computer.process.input"}
	processes  = []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	taskReads  = []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	taskEffect = []string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}
)

// Offer is what of the tools one connection can serve.
type Offer struct {
	served   map[string]bool
	Commands authority.Commands
	// ShellRefusal explains a withheld launch. It grants no method.
	ShellRefusal string
}

// Judge reads what the engine says it serves on this connection. codex says
// that the connection was opened with a selected Codex turn.
func Judge(capabilities []string, codex bool) (Offer, error) {
	times := map[string]int{}
	for _, name := range capabilities {
		times[name]++
	}
	among := func(set []string) (count int) {
		for _, name := range set {
			if times[name] > 0 {
				count++
			}
		}
		return count
	}
	if codex != (times[selectedRead] > 0) || times[selectedRead] > 1 {
		return Offer{}, ErrCodex
	}
	effects := among(taskEffect)
	if slices.ContainsFunc(slices.Concat(taskReads, taskEffect), func(name string) bool { return times[name] > 1 }) ||
		effects > 0 && among(taskReads) != len(taskReads) {
		return Offer{}, ErrTasks
	}
	if count := among(mutations); count != 0 && count != len(mutations) {
		return Offer{}, ErrMutations
	}
	if count := among(jobs); count != 0 && (count != len(jobs) || among(processes) != len(processes)) {
		return Offer{}, ErrProcesses
	}
	if count := among(processes); count != 0 && count != len(processes) {
		return Offer{}, ErrProcesses
	}
	offer := Offer{served: map[string]bool{}}
	for name := range times {
		offer.served[name] = true
	}
	return offer, nil
}

// Eligible is what the engine offers to a connection that was opened so, where
// that can be served.
func Eligible(capabilities []string, opened connector.Opened) (Offer, error) {
	offer, err := Judge(capabilities, opened.CodexRead != nil)
	if err != nil {
		return Offer{}, err
	}
	if read := opened.CodexRead; read != nil &&
		(read.Binding.Provider != "codex" || read.Binding.HostID != "codex" || read.Binding.ProfileID != opened.Endpoint.Binding.ProfileID) {
		return Offer{}, ErrCodex
	}
	// The engine tells the connector of a change or of a command by its
	// generation, so zero names none. Compared as a number: "00" is zero too.
	generation, err := strconv.ParseUint(opened.Endpoint.Binding.ConnectorGeneration, 10, 64)
	if (offer.Serves("computer.workspace.write") || offer.Serves("computer.process.start")) && (err != nil || generation == 0) {
		return Offer{}, errGeneration
	}
	if opened.Commands == authority.FullCommands && offer.Serves("computer.process.start") && !offer.Serves("computer.process.list") {
		return Offer{}, ErrProcesses
	}
	offer.Commands = opened.Commands
	if opened.ShellRefusal != nil {
		offer.ShellRefusal = *opened.ShellRefusal
	}
	return offer, nil
}

// Serves says whether the engine offers one method.
func (o Offer) Serves(method string) bool { return o.served[method] }

func (o Offer) mutates() bool { return o.Serves(mutations[0]) }
func (o Offer) full() bool {
	return o.Commands == authority.FullCommands && o.runs() && o.Serves(jobs[0]) && o.Serves(jobs[1])
}
func (o Offer) runs() bool { return o.Serves(processes[0]) }
func (o Offer) tasks() bool {
	return slices.ContainsFunc(taskReads, o.Serves)
}
