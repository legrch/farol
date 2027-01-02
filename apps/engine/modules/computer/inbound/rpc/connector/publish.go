package connector

import (
	"slices"

	"github.com/legrch/farol/pkg/socket"
)

// Published are the methods of the Computer that a connector's socket may serve,
// beside those of its log.
// A command is started, read and cancelled, or none of it is served.
func Published() socket.Published {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	// Only Full access has these two, and never without the three above.
	full := append(slices.Clone(process), "computer.process.list", "computer.process.input")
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
		"computer.process.list":            full,
		"computer.process.input":           full,
		"computer.process.cancel":          process,
	}
}
