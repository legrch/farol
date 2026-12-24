// Package bind opens the typed calls for the desktop. Each module lists its own
// in the file of its name; a procedure that is registered and not listed there is
// served nowhere.
package bind

import (
	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Module is what one module puts on the registry and opens there.
type Module struct {
	register   func(*connect.Server)
	procedures []string
	methods    func(opened map[string]rpc.Method) []map[string]envelope.Method
}

// Open is the desktop methods of the modules over one registry, which has no
// listener. Two procedures with one name fail it.
func Open(modules ...Module) (map[string]envelope.Method, error) {
	server := connect.NewServer()
	var procedures []string
	for _, module := range modules {
		module.register(server)
		procedures = append(procedures, module.procedures...)
	}
	opened, err := rpc.Bind(server, invocation.Name, procedures...)
	if err != nil {
		return nil, err
	}
	var sets []map[string]envelope.Method
	for _, module := range modules {
		sets = append(sets, module.methods(opened)...)
	}
	return envelope.Merge(sets...)
}
