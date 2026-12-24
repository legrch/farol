package connector

import "github.com/legrch/farol/transport/desktop"

// Published are the methods of this package that a connector's socket may serve.
// The trusted boot owner selects the complete process slice or none of it.
func Published() desktop.Published {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	return desktop.Published{
		"computer.workspace.search": nil, "computer.workspace.read": nil, "computer.workspace.list": nil,
		"computer.workspace.catalogue": nil, "computer.workspace.bootstrap": nil,
		"computer.connector.verify": nil, "computer.connector.catalogueverify": nil, "computer.connector.verification": nil,
		"computer.workspace.write": nil, "computer.workspace.edit": nil, "computer.workspace.remove": nil, "computer.workspace.mutation.read": nil,
		"computer.process.start": process, "computer.process.read": process, "computer.process.cancel": process,
	}
}
