package invocation

import (
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

// Only what a group lists is opened, and one group alone serves a name.
func TestAGroupOpensWhatItLists(t *testing.T) {
	group := func(procedures ...string) Group {
		return Group{
			Register: func(server *connect.Server) {
				chatv1connect.RegisterOperationServiceHandler(server, &ledger{})
			},
			Procedures: procedures,
			Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
				return []map[string]envelope.Method{Opened(opened, map[string]Served{
					"chat.operation.acknowledge": acknowledge.Effect(passed),
					"chat.operation.recover":     acknowledge.Effect(passed),
				})}
			},
		}
	}
	methods, err := Open(group(chatv1connect.OperationServiceAcknowledgeProcedure))
	if err != nil || len(methods) != 1 || methods["chat.operation.acknowledge"].Handle == nil {
		t.Error(methods, err)
	}
	again := group()
	again.Register = func(*connect.Server) {}
	if methods, err := Open(group(chatv1connect.OperationServiceAcknowledgeProcedure), again); err == nil {
		t.Error("two groups served one name", methods)
	}
	if methods, err := Open(group("/farol.chat.v1.OperationService/Missing")); err == nil {
		t.Error("a missing procedure was opened", methods)
	}
}
