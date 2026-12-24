package invocation

import (
	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

// Group is what one owner puts on the registry and opens there.
type Group struct {
	Register func(*connect.Server)
	// Procedures are the opened ones. One that is registered and not listed is
	// served nowhere.
	Procedures []string
	Methods    func(opened map[string]rpc.Method) []map[string]envelope.Method
}

// Open is the desktop methods of the groups over one registry, which has no
// listener. Two procedures with one name fail it, and so do two groups that serve
// one name.
func Open(groups ...Group) (map[string]envelope.Method, error) {
	server := connect.NewServer()
	var procedures []string
	for _, group := range groups {
		group.Register(server)
		procedures = append(procedures, group.Procedures...)
	}
	opened, err := rpc.Bind(server, Name, procedures...)
	if err != nil {
		return nil, err
	}
	var sets []map[string]envelope.Method
	for _, group := range groups {
		sets = append(sets, group.Methods(opened)...)
	}
	return envelope.Merge(sets...)
}
