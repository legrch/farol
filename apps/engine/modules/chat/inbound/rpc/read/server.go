// Package read is the typed inbound adapter of the read-only ChatGPT task: the
// chat.readonly.* methods over its one owner. The desktop app picks the file,
// observes the account on the page and shows the preview; every other step is
// taken by the owner.
//
// An "ok" answer is done, a "refused" one sent nothing and an "unknown" one may
// have. No answer and no code carries a prompt or the text of a file.
package read

import (
	"context"

	"connectrpc.com/connect/v2"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the consumer-owned view of the read-only task's owner.
type Owner interface {
	Prepare(context.Context, service.PrepareCommand) (*service.PrepareResult, error)
	Approve(context.Context, service.ApproveCommand) (*service.ApproveResult, error)
	Discard(context.Context, service.DiscardCommand) (*service.DiscardResult, error)
	Submit(context.Context, service.SubmitCommand) (*service.SubmitResult, error)
}

// Mapping is how the adapters beside this one spell what they own. Composition
// supplies it.
type Mapping struct {
	// Facts is what the owner judges a task by.
	Facts func(*chatv1.TaskFacts) task.Facts
	// Policy is the configured models as the model policy takes them.
	Policy func(*chatv1.TurnModelPolicy, []*chatv1.TurnModelProfile) (domainselection.TaskPolicy, []domainselection.BrowserProfile, error)
	// Started is a turn and the model it was made for, as a start answers them.
	Started func(*chatv1.TurnHandle, domainselection.Capture) *chatv1.TurnStarted
}

// Server holds the one owner of the read-only task.
type Server struct {
	reads   Owner
	mapping Mapping
}

// New returns the server over reads.
func New(reads Owner, mapping Mapping) *Server { return &Server{reads, mapping} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterReadServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Preparation and discard
// write Chat's journal and stay on the pipe reader: a browser reply that is read
// during such a write can resume an observation against a pending Chat writer,
// which fences Chat. Approval and Send may wait for that reader, so they leave
// it.
//
// So submit withdraws a preview that is over off the reader. No observation can
// be resumed then: the desktop admits no preview and no Send beside a running
// conversation, whose page is the only one that is observed. Its tests hold it to
// that in apps/desktop/configuration/chatgpt.test.ts ("the saved conversation
// between a preview and its Send").
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.readonly.prepare": preparing.Effect(refusal),
		"chat.readonly.approve": approving.Effect(refusal).Beside(),
		"chat.readonly.discard": discarding.Effect(refusal),
		"chat.readonly.submit":  submitting.Effect(refusal).Beside(),
	})
}

// named is the operation ID of the call, which every method judges before
// anything else.
func named(ctx context.Context) (string, error) {
	operation := invocation.Operation(ctx)
	if !envelope.ValidID(operation) {
		return "", errRequest
	}
	return operation, nil
}
