package capability

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

var (
	// ErrUnknownTool is a name that the connection offers no tool for.
	ErrUnknownTool = errors.New("this connection offers no such tool")
	// ErrArguments is arguments that are not one JSON object, which the protocol
	// refuses before any tool is asked.
	ErrArguments = errors.New("the arguments of a tool are not a JSON object")
)

// CodeUnstarted is the code of a call that its client withdrew before anything
// of it began.
const CodeUnstarted = "computer_mcp_aborted_before_dispatch"

type ToolOpenResult struct {
	Registry ToolRegistry
	Settle   func(context.Context)
}

// ToolEntry opens the tools of one connector connection that has joined.
type ToolEntry interface {
	// Open must not make a call that changes anything. A failure ends the
	// process before it has served anybody. Settle finishes what the tools keep
	// beside the engine: it is called once, before the connection leaves, and is
	// bounded by its context.
	Open(context.Context, ToolSession) (*ToolOpenResult, error)
}

// ToolSession is what the tools of one connection are about.
type ToolSession struct {
	Launch clientport.MemberLaunch
	// Member serves Call and Capabilities to the tools. Joining, observing,
	// leaving and closing belong to the caller.
	Member clientport.Member
	Gate   ToolGate
}

type CallParams struct {
	Name      string
	Arguments []byte
}

// ToolRegistry is the tools of one connection. Every JSON document of it is
// spelled as JSON.stringify spells it, because a client sees its bytes.
type ToolRegistry interface {
	// List is the result of tools/list as JSON.
	List() []byte
	// Call is the result of tools/call as JSON; Arguments is a JSON object, or
	// empty for none. It may run concurrently with every other call. All work
	// goes through the gate, under the context given here, which ends when the
	// client cancels. ErrUnknownTool and ErrArguments mean that no tool was asked;
	// every failure of a tool itself is a result.
	Call(context.Context, CallParams) ([]byte, error)
}

// ToolGate decides whether a call may start and what its outcome counts as. The
// tools own the work and every word of an answer.
type ToolGate interface {
	// Pass runs the work of one call once and returns its last answer.
	Pass(context.Context, ToolWork) *document.Object
}

type FailParams struct {
	Attempt ToolAttempt
	Status  string
	Code    string
}

type ToolFinishParams struct {
	Attempt ToolAttempt
	Answer  *document.Object
}

// ToolWork is the work of one call whose arguments are sound. An answer is the
// structured content that a client gets. The gate reads three members of it:
// status, which is ok, unavailable, unsupported, refused or unknown, code, and
// whether there is data.
type ToolWork interface {
	Effect() ToolEffect
	// Run does the work. Its context ends neither with a client's cancellation
	// nor with a Stop: work that waits between two reads watches the attempt's
	// Over.
	Run(context.Context, ToolAttempt) *document.Object
	// Fail is the answer without an outcome of the engine.
	Fail(FailParams) *document.Object
	// Finish takes the final answer and gives it its last words. It is called
	// exactly once, also for work that never ran and for work that a closing
	// process answered while Run was still under way.
	Finish(context.Context, ToolFinishParams) *document.Object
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
	Family      string
	OperationID string
}

// ToolAttempt is one run of a call.
type ToolAttempt struct {
	// Resent says that this connection may already have had this effect.
	Resent bool
	// Over is closed when nobody waits for more of an answer: the client
	// cancelled, a Stop arrived or the process closes.
	Over <-chan struct{}
}
