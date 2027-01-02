package connector

import "github.com/legrch/farol/pkg/socket"

// Published are the methods of the Computer that a connector's socket may serve,
// beside those of its log.
// The trusted boot owner selects the complete process slice or none of it.
func Published() socket.Published {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	return socket.Published{
		"computer.workspace.search":        nil,
		"computer.workspace.read":          nil,
		"computer.workspace.list":          nil,
		"computer.workspace.catalogue":     nil,
		"computer.workspace.bootstrap":     nil,
		"computer.connector.verification":  nil,
		"computer.workspace.write":         nil,
		"computer.workspace.edit":          nil,
		"computer.workspace.remove":        nil,
		"computer.workspace.mutation.read": nil,
		"computer.process.start":           process,
		"computer.process.read":            process,
		"computer.process.list":            process,
		"computer.process.input":           process,
		"computer.process.cancel":          process,
	}
}
