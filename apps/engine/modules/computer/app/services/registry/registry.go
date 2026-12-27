// Package registry offers the tools of one connector connection: their list and
// the call of one by name. It reads both from the one table of package
// catalogue, asks the engine over the connection and says what came of it. An
// effect is sent once and never again by this package: where its answer is lost
// the outcome stays unknown.
package registry

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

var (
	// ErrUnknownTool is a name that this connection offers no tool for.
	ErrUnknownTool = errors.New("this connection offers no such tool")
	// ErrArguments is arguments that are not one JSON object, which the protocol
	// refuses before any tool is asked.
	ErrArguments = errors.New("the arguments of a tool are not a JSON object")
)

// Clock is the time that deadlines and waits are measured by.
type Clock interface{ Now() time.Time }

// Dependencies are the registry's ports. Lifecycle and Journal may be nil: such
// a process never closes, and has no log to look in.
type Dependencies struct {
	Member    client.Member
	Launch    client.MemberLaunch
	Shapes    client.Shapes
	IDs       client.IDs
	Timers    client.Timers
	Clock     Clock
	Lifecycle client.MemberLifecycle
	Journal   client.MemberJournal
}

// Registry is the tools of one connection. It is safe for concurrent use.
type Registry struct {
	deps    Dependencies
	offer   catalogue.Offer
	tools   map[string]catalogue.Tool
	list    []byte
	context *document.Object
	// The identity of this connection as the wire has it.
	binding, execution, selection *document.Object
	// state holds the memory of this connection while nobody uses it.
	state chan *memory
}

// memory is what one connection remembers of its operations.
type memory struct {
	// sent has the operation IDs under which this connection may have had an
	// effect, by kind, with the calls that are under way or ended without a
	// refusal.
	sent ledger[int]
	// starts has the commands started, by operation ID.
	starts ledger[start]
}

// start is one command, without its text or its input.
type start struct {
	asked  string
	handle string
}

// New composes the registry over a connection whose handshake is done. It
// refuses an engine that serves an unusable part of a set of methods.
func New(deps Dependencies) (*Registry, error) {
	opened := deps.Launch.Opened
	offer, err := catalogue.Judge(deps.Member.Capabilities(), opened.CodexRead != nil)
	if err != nil {
		return nil, err
	}
	b, e := opened.Endpoint.Binding, opened.Execution
	if read := opened.CodexRead; read != nil &&
		(read.Binding.Provider != "codex" || read.Binding.HostID != "codex" || read.Binding.ProfileID != b.ProfileID) {
		return nil, catalogue.ErrCodex
	}
	r := &Registry{
		deps: deps, offer: offer, tools: map[string]catalogue.Tool{}, state: make(chan *memory, 1),
		context: document.New(pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration)),
		binding: document.New(pair("buildId", b.BuildID), pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration),
			pair("runtimeId", b.RuntimeID), pair("connectorGeneration", b.ConnectorGeneration)),
		execution: document.New(pair("ownerId", e.OwnerID), pair("sessionId", e.SessionID), pair("taskId", e.TaskID), pair("taskEpoch", e.TaskEpoch),
			pair("participantId", e.ParticipantID), pair("turnId", e.TurnID), pair("generation", e.Generation)),
		selection: response.Selection(opened.CodexRead),
	}
	r.state <- &memory{}
	served := catalogue.Served(offer)
	r.list = catalogue.List(served)
	for _, tool := range served {
		r.tools[tool.Name] = tool
	}
	return r, nil
}

// List is the result of tools/list as JSON.
func (r *Registry) List() []byte { return r.list }

// Call is the result of tools/call as JSON: content, structuredContent and, for
// an answer that is not ok, isError. arguments may be empty for none. An error
// means that no tool was asked and that the caller owes a protocol error; every
// failure of a tool itself is a result.
//
// A call whose context ends is still waited for: what the engine then answers
// decides what a later call with its operation ID is told.
func (r *Registry) Call(ctx context.Context, name string, arguments []byte) ([]byte, error) {
	tool, ok := r.tools[name]
	if !ok {
		return nil, ErrUnknownTool
	}
	if len(arguments) == 0 {
		arguments = []byte("{}")
	}
	value, err := document.Decode(arguments)
	input, ok := value.(*document.Object)
	if err != nil || !ok {
		return nil, ErrArguments
	}
	// The protocol's own reader leaves this one name out.
	input = input.Without("__proto__")
	if wrong := tool.Input.Check(input); wrong != "" {
		text := codec.QuoteUTF16(nil, "Input validation error: Invalid arguments for tool "+name+": "+wrong)
		return []byte(`{"content":[{"type":"text","text":` + string(text) + `}],"isError":true}`), nil
	}
	input, _ = tool.Input.Clean(input).(*document.Object)
	id, err := r.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	one := &attempt{registry: r, tool: tool, input: input, id: id, operationID: input.Text("operationId")}
	return encoded(one.run(ctx)), nil
}

// encoded is one answer, given twice, which about doubles its bytes: a client
// that takes no structured content reads the text.
func encoded(answer *document.Object) []byte {
	raw := document.Compact(answer)
	out := codec.QuoteUTF16([]byte(`{"content":[{"type":"text","text":`), string(raw))
	out = append(append(out, `}],"structuredContent":`...), raw...)
	if answer.Text("status") != "ok" {
		out = append(out, `,"isError":true`...)
	}
	return append(out, '}')
}

func pair(key string, value any) document.Pair { return document.Pair{Key: key, Value: value} }

// valid asks the wire about a value.
func (r *Registry) valid(name string, value any) bool {
	return r.deps.Shapes.Valid(name, document.Compact(value))
}

// locked runs one step on the connection's memory.
func (r *Registry) locked(step func(*memory)) {
	held := <-r.state
	step(held)
	r.state <- held
}
