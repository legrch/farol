package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ToolEntry opens the tools of one connector connection that has joined.
type ToolEntry interface {
	// Open must not make a call that changes anything. A failure ends the
	// process before it has served anybody. settle finishes what the tools keep
	// beside the engine: it is called once, before the connection leaves, and is
	// bounded by its context.
	Open(context.Context, ToolSession) (registry ToolRegistry, settle func(context.Context), err error)
}

// ToolSession is what the tools of one connection are about.
type ToolSession struct {
	Binding         connector.Binding
	Execution       connector.Execution
	ChallengeSHA256 string
	// Member serves Call and Capabilities to the tools. Joining, observing,
	// leaving and closing belong to the caller.
	Member client.Member
	Gate   ToolGate
}

// ToolRegistry is the tools of one connection. Every JSON document of it is
// spelled as JSON.stringify spells it, because a client sees its bytes.
type ToolRegistry interface {
	// List is the tools that a set of engine methods can serve, in the order a
	// client sees them.
	List(capabilities []string) []Tool
	// Call does one call of a listed tool; arguments is a JSON object. It may run
	// concurrently with every other call. All work goes through the gate, under
	// the context given here, which ends when the client cancels.
	Call(ctx context.Context, name string, arguments []byte) ToolResult
}

// ToolGate decides whether a call may start and what its outcome counts as. The
// tools own the work and every word of an answer.
type ToolGate interface {
	// Pass runs the work of one call once and returns its last answer.
	Pass(context.Context, ToolWork) ToolAnswer
}

// Tool is one listed tool: Definition is its whole tools/list element.
type Tool struct {
	Name       string
	Definition []byte
}

// ToolResult is what a client gets. A Problem is said as text alone and is an
// error; it is for arguments that no work can start with. Otherwise Body is the
// structured content, a JSON object, and Failed marks it as an error.
type ToolResult struct {
	Problem string
	Body    []byte
	Failed  bool
}

// ToolWork is the work of one call whose arguments are sound.
type ToolWork interface {
	Effect() ToolEffect
	// Run does the work. Its context ends neither with a client's cancellation
	// nor with a Stop: work that waits between two reads watches the attempt's
	// Over. An error classified by the failure package becomes the answer Fail
	// makes of it.
	Run(context.Context, ToolAttempt) (ToolAnswer, error)
	// Fail is the answer without an outcome of the engine.
	Fail(attempt ToolAttempt, status, code string) ToolAnswer
	// Finish takes the final answer and gives it its last words. It is called
	// exactly once, also for work that never ran and for work that a closing
	// process answered while Run was still under way.
	Finish(context.Context, ToolAttempt, ToolAnswer) ToolAnswer
}

// ToolEffect is what a call may leave behind.
type ToolEffect struct {
	// Effect says that the call has an effect, whose unknown outcome the
	// connection keeps until it leaves.
	Effect bool
	// Changes says that the call may have recorded something, so that one
	// without an answer is unknown. Every effect changes.
	Changes bool
	// Family and OperationID name the effect. The same pair again is a resent
	// call. An empty OperationID names none.
	Family, OperationID string
}

// ToolAttempt is one run of a call.
type ToolAttempt struct {
	RequestID string
	// Resent says that this connection may already have had this effect.
	Resent bool
	// Over is closed when nobody waits for more of an answer: the client
	// cancelled, a Stop arrived or the process closes.
	Over <-chan struct{}
}

// ToolAnswer is one answer of the work. Status is ok, unavailable, unsupported,
// refused or unknown. HasData says that the engine sent data with it. Body is
// the whole structured content, a JSON object.
type ToolAnswer struct {
	Status  string
	Code    string
	HasData bool
	Body    []byte
}
