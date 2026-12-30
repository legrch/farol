// Package registry offers the tools of one connector connection: their list and
// the call of one by name. It reads both from the one table of package
// catalogue, asks the engine over the connection and says what came of it. An
// effect is sent once and never again by this package: where its answer is lost
// the outcome stays unknown.
package registry

import (
	"context"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

// Clock is the time that deadlines and waits are measured by.
type Clock interface{ Now() time.Time }

// Dependencies are the registry's ports, all of them required.
type Dependencies struct {
	Shapes   client.Shapes
	IDs      client.IDs
	Timers   client.Timers
	Clock    Clock
	Journals client.JournalEntry
}

// Entry opens a registry for each connection.
type Entry struct{ dependencies Dependencies }

// NewEntry returns the entry over its dependencies.
func NewEntry(dependencies Dependencies) *Entry { return &Entry{dependencies: dependencies} }

// Open opens the log of a connection that has joined, then its tools. It refuses
// an engine that serves an unusable part of a set of methods.
func (e *Entry) Open(ctx context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	offer, err := judged(session)
	if err != nil {
		return nil, nil, err
	}
	journal, err := e.dependencies.Journals.Open(ctx, session.Member, session.Launch.Opened.Endpoint.Binding)
	if err != nil {
		return nil, nil, err
	}
	return newRegistry(e.dependencies, session, journal, offer), journal.Close, nil
}

// Registry is the tools of one connection. It is safe for concurrent use.
type Registry struct {
	deps    Dependencies
	session capability.ToolSession
	journal client.MemberJournal
	offer   catalogue.Offer
	tools   map[string]catalogue.Tool
	list    []byte
	context *document.Object
	// The identity of this connection as the wire has it.
	binding, execution, selection *document.Object
	// state holds the commands that this connection started, by operation ID,
	// while nobody uses them.
	state chan *ledger[start]
}

// start is one command, without its text or its input.
type start struct {
	asked  string
	handle string
	target client.JournalTarget
}

// judged is what the engine offers, where that can be served.
func judged(session capability.ToolSession) (catalogue.Offer, error) {
	opened := session.Launch.Opened
	offer, err := catalogue.Judge(session.Member.Capabilities(), opened.CodexRead != nil)
	if err != nil {
		return catalogue.Offer{}, err
	}
	if read := opened.CodexRead; read != nil &&
		(read.Binding.Provider != "codex" || read.Binding.HostID != "codex" || read.Binding.ProfileID != opened.Endpoint.Binding.ProfileID) {
		return catalogue.Offer{}, catalogue.ErrCodex
	}
	// The engine tells the connector of a change or of a command by its
	// generation, so zero names none. Compared as a number: "00" is zero too.
	generation, err := strconv.ParseUint(opened.Endpoint.Binding.ConnectorGeneration, 10, 64)
	if (offer.Serves("computer.workspace.write") || offer.Serves("computer.process.start")) && (err != nil || generation == 0) {
		return catalogue.Offer{}, catalogue.ErrGeneration
	}
	if opened.Commands == authority.FullCommands && offer.Serves("computer.process.start") && !offer.Serves("computer.process.list") {
		return catalogue.Offer{}, catalogue.ErrProcesses
	}
	offer.Commands = opened.Commands
	if opened.ShellRefusal != nil {
		offer.ShellRefusal = *opened.ShellRefusal
	}
	return offer, nil
}

func newRegistry(deps Dependencies, session capability.ToolSession, journal client.MemberJournal, offer catalogue.Offer) *Registry {
	b, e := session.Launch.Opened.Endpoint.Binding, session.Launch.Opened.Execution
	r := &Registry{
		deps: deps, session: session, journal: journal, offer: offer, tools: map[string]catalogue.Tool{}, state: make(chan *ledger[start], 1),
		context: document.New(pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration)),
		binding: document.New(pair("buildId", b.BuildID), pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration),
			pair("runtimeId", b.RuntimeID), pair("connectorGeneration", b.ConnectorGeneration)),
		execution: document.New(pair("ownerId", e.OwnerID), pair("sessionId", e.SessionID), pair("taskId", e.TaskID), pair("taskEpoch", e.TaskEpoch),
			pair("participantId", e.ParticipantID), pair("turnId", e.TurnID), pair("generation", e.Generation)),
		selection: response.Selection(session.Launch.Opened.CodexRead),
	}
	r.state <- &ledger[start]{}
	served := catalogue.Served(offer)
	r.list = catalogue.List(served)
	for _, tool := range served {
		r.tools[tool.Name] = tool
	}
	return r
}

// List is the result of tools/list as JSON.
func (r *Registry) List() []byte { return r.list }

// Call is the result of tools/call as JSON: content, structuredContent and, for
// an answer that is not ok, isError. arguments may be empty for none. An error
// means that no tool was asked and that the caller owes a protocol error; every
// failure of a tool itself is a result.
func (r *Registry) Call(ctx context.Context, name string, arguments []byte) ([]byte, error) {
	tool, ok := r.tools[name]
	if !ok {
		return nil, capability.ErrUnknownTool
	}
	if len(arguments) == 0 {
		arguments = []byte("{}")
	}
	value, err := document.Decode(arguments)
	input, ok := value.(*document.Object)
	if err != nil || !ok {
		return nil, capability.ErrArguments
	}
	// The protocol's own reader leaves this one name out.
	input = input.Without("__proto__")
	if wrong := tool.Input.Check(input); wrong != "" {
		text := codec.QuoteUTF16(nil, "Input validation error: Invalid arguments for tool "+name+": "+wrong)
		return []byte(`{"content":[{"type":"text","text":` + string(text) + `}],"isError":true}`), nil
	}
	input, _ = tool.Input.Clean(input).(*document.Object)
	off := tool.Kind == catalogue.Start && r.offer.Commands != authority.WorkspaceCommands && r.offer.Commands != authority.FullCommands
	input, mismatch := r.moded(tool, input)
	// Sending a start again under an ID that this connection already sent could
	// run its command twice, whatever form the call has now.
	sent := mismatch != "" && tool.Kind == catalogue.Start && r.sent(input.Text("operationId"))
	if mismatch != "" && !off && !sent {
		// Nothing was asked or recorded, so a corrected call is safe.
		return encoded(document.New(pair("status", "refused"), pair("code", "PROCESS_ACCESS_MISMATCH"), pair("retry", "corrected"), pair("message", mismatch))), nil
	}
	id, err := r.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	one := &attempt{registry: r, tool: tool, input: input, id: id, operationID: input.Text("operationId")}
	switch {
	case off:
		return encoded(one.failure("refused", "AUTHORITY_COMMAND_DENIED").With("message", outcome.StartsOff)), nil
	case sent:
		return encoded(one.failure("unknown", "PROCESS_OUTCOME_UNKNOWN")), nil
	}
	one.end = r.journal.Begin(one.recorded())
	return encoded(r.session.Gate.Pass(ctx, one)), nil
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

// locked runs one step on the commands that were started.
func (r *Registry) locked(step func(*ledger[start])) {
	held := <-r.state
	step(held)
	r.state <- held
}
