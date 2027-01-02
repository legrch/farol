package catalogue

import (
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/input"
)

var (
	mutations  = []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"}
	jobs       = []string{"computer.process.list", "computer.process.input"}
	processes  = []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	taskReads  = []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	taskEffect = []string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}
)

// Offer is what of the tools one connection can serve.
type Offer struct {
	local    bool
	served   map[string]bool
	Commands authority.Commands
	// ShellRefusal explains a withheld launch. It grants no method.
	ShellRefusal string
}

// Judge reads what the engine says it serves on this connection.
func Judge(capabilities []string) (Offer, error) {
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
	effects := among(taskEffect)
	if slices.ContainsFunc(slices.Concat(taskReads, taskEffect), func(name string) bool { return times[name] > 1 }) ||
		effects > 0 && among(taskReads) != len(taskReads) {
		return Offer{}, domain.ErrTasks
	}
	if count := among(mutations); count != 0 && count != len(mutations) {
		return Offer{}, domain.ErrMutations
	}
	if count := among(jobs); count != 0 && (count != len(jobs) || among(processes) != len(processes)) {
		return Offer{}, domain.ErrProcesses
	}
	if count := among(processes); count != 0 && count != len(processes) {
		return Offer{}, domain.ErrProcesses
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
	offer, err := Judge(capabilities)
	if err != nil {
		return Offer{}, err
	}
	// The engine tells the connector of a change or of a command by its
	// generation, so zero names none. Compared as a number: "00" is zero too.
	generation, err := strconv.ParseUint(opened.Endpoint.Binding.ConnectorGeneration, 10, 64)
	if (offer.Serves("computer.workspace.write") || offer.Serves("computer.process.start")) && (err != nil || generation == 0) {
		return Offer{}, domain.ErrGeneration
	}
	if opened.Commands == authority.FullCommands && offer.Serves("computer.process.start") && !offer.Serves("computer.process.list") {
		return Offer{}, domain.ErrProcesses
	}
	offer.Commands = opened.Commands
	if opened.ShellRefusal != nil {
		offer.ShellRefusal = *opened.ShellRefusal
	}
	return offer, nil
}

// Serves says whether the engine offers one method.
func (o Offer) Serves(method string) bool {
	return o.served[method]
}

// Offers says whether this connection can serve the tool now.
func (o Offer) Offers(tool Tool) bool {
	if o.local {
		return tool.Family == Connection || o.Serves(tool.Method) && (tool.needs == nil || tool.needs(o))
	}
	return tool.Always || o.Serves(tool.Method) && (tool.needs == nil || tool.needs(o))
}

// FullOnly says that the tool works only where Commands are set to Full access.
func (t Tool) FullOnly() bool {
	return slices.Contains(jobs, t.Method)
}

func (o Offer) mutates() bool {
	return o.Serves(mutations[0])
}

func (o Offer) full() bool {
	return o.Commands == authority.FullCommands && o.runs() && o.Serves(jobs[0]) && o.Serves(jobs[1])
}

func (o Offer) runs() bool {
	return o.Serves(processes[0])
}

// Restrict removes methods before the socket advertises its capabilities.
// The narrowed policy already accounts for the host's available executors.
func Restrict[M any](client identity.Client, policy authority.Policy, methods map[string]M) {
	if client != identity.ClaudeLocal {
		return
	}
	for name := range methods {
		if !permitted(policy, name) {
			delete(methods, name)
		}
	}
}

func permitted(policy authority.Policy, name string) bool {
	switch name {
	case "computer.workspace.catalogue", "computer.workspace.bootstrap", "computer.workspace.list":
		return slices.Contains(policy.Capabilities, authority.List)
	case "computer.workspace.read", "operation.log.lookup":
		return slices.Contains(policy.Capabilities, authority.Read)
	case "computer.workspace.search":
		return slices.Contains(policy.Capabilities, authority.Search)
	// The process records its own calls whatever they may do. The names of the
	// owner's other folders are not for it.
	case "operation.log.append", "operation.log.flush":
		return true
	}
	if slices.Contains(mutations, name) {
		return slices.Contains(policy.Capabilities, authority.Write)
	}
	if slices.Contains(processes, name) {
		return policy.Commands == authority.WorkspaceCommands && slices.Contains(policy.Capabilities, authority.Shell)
	}
	return false
}

// ForClaude applies the same allowlist to discovery and to a call made by name.
// An older or more generous peer cannot add tasks or a full shell.
func (o Offer) ForClaude() (Offer, []Tool, []byte) {
	o.local = true
	if o.Commands != authority.WorkspaceCommands || !o.runs() {
		o.Commands = authority.NoCommands
	}
	allowed := map[string]bool{}
	for _, tool := range table {
		switch tool.Family {
		case Workspace, Diagnostic, Mutation:
			allowed[tool.Method] = o.Serves(tool.Method)
		case Process:
			allowed[tool.Method] = !tool.FullOnly() && o.Commands == authority.WorkspaceCommands && o.Serves(tool.Method)
		}
	}
	o.served = allowed
	selected := []Tool{}
	for _, tool := range table {
		if !o.Offers(tool) {
			continue
		}
		switch tool.Family {
		case Connection:
			tool.Description = "Check this local Claude connection and its registered tools. No file or command is tested."
		case Process:
			tool = workspaceOnly(tool)
		}
		selected = append(selected, tool)
	}
	return o, selected, describe(selected)
}

func workspaceOnly(tool Tool) Tool {
	tool.OpenWorld = false
	// Copy the schema before narrowing. Other connections share the table.
	tool.Input.Fields = slices.DeleteFunc(slices.Clone(tool.Input.Fields), func(f input.Field) bool {
		return f.Name == "keepStdinOpen" || f.Name == "tail"
	})
	for i := range tool.Input.Fields {
		f := &tool.Input.Fields[i]
		switch f.Name {
		case "access":
			f.Pattern = "^workspace$"
		case "workspaceId", "write":
			f.Optional = false
		}
	}
	if tool.Kind == Start {
		tool.Description = "Start one sandboxed command in an approved workspace without network access. Supply a new operationId, workspaceId, relativeCwd, command and write. Leave access out or use workspace. Never retry an unknown start."
	} else if tool.Kind == Read {
		tool.Description = "Read the output of a workspace command started on this connection by its operationId and handle."
	} else {
		tool.Description = "Cancel a workspace command started on this connection. Acknowledgement alone does not prove it ended."
	}
	return tool
}
