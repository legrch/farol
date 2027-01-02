package registry

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// connection is the tools of one connection. It is safe for concurrent use.
type connection struct {
	source  audit.Source
	deps    Deps
	session capabilityport.ToolSession
	log     clientport.MemberLog
	offer   catalogue.Offer
	tools   map[string]catalogue.Tool
	list    []byte
	context *document.Object
	// The identity of this connection as the wire has it.
	binding   *document.Object
	execution *document.Object
	// state holds the commands that this connection started, by operation ID,
	// while nobody uses them.
	state chan *ledger[start]
}

func pair(key string, value any) document.Pair {
	return document.Pair{
		Key:   key,
		Value: value,
	}
}

// valid asks the wire about a value.
func (r *connection) valid(name string, value any) bool {
	return r.deps.Shapes.Valid(clientport.ValidParams{
		Name: name,
		Raw:  document.Compact(value),
	})
}
