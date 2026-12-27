package client

import "context"

// EngineLaunch is what the host of an engine says about the start it asks for.
// Diagnostics takes what the engine writes on its standard error.
type EngineLaunch struct {
	StateDirectory, Home string
	Diagnostics          Diagnostics
}

// Diagnostics takes diagnostic bytes as they come.
type Diagnostics interface {
	Write([]byte) (int, error)
}

// EngineIdentity is what a serving engine says it is.
type EngineIdentity struct{ ProfileID, BuildID string }

// EngineExit is how an engine's process left. Refusal is the code the engine
// gave for why it would not serve, empty where it gave none.
type EngineExit struct {
	Code      int
	Signalled bool
	Refusal   string
}

// EngineEntry starts an engine as a child of its host.
type EngineEntry interface {
	Start(EngineLaunch) (Engine, error)
}

// Engine is one engine process that its host speaks to, one request at a time.
// A request is sent once. It waits for its answer until the engine gives it,
// the engine's answers end or ctx ends.
type Engine interface {
	// Greet makes the handshake. A refused one fails with the engine's code.
	Greet(context.Context) (EngineIdentity, error)
	// Flush is the closing flush of the operations log.
	Flush(context.Context) error
	// Drain closes the engine's session and fails unless it says it is drained.
	Drain(context.Context) error
	// CloseInput ends the engine's input, at which an engine leaves by itself.
	CloseInput()
	// Exited is closed once the process left and was reaped.
	Exited() <-chan struct{}
	// Exit is how it left; it is valid once Exited is closed.
	Exit() EngineExit
	// Kill ends exactly this process.
	Kill()
}
