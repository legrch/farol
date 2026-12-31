package run

import (
	"regexp"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The codes of the host's own failures. An engine that refuses a start keeps
// its own.
const (
	codeNotStarted   = "RUN_ENGINE_NOT_STARTED"
	codeEnded        = "RUN_ENGINE_ENDED"
	codeStartRefused = "RUN_START_REFUSED"
	CodeUnconfirmed  = "RUN_END_UNCONFIRMED"
)

// The limits of the desktop's own Quit: the wait for the connector's stop, for
// the log's closing flush, for the answer to the close, for the engine to leave
// once its input ended, and for a killed engine to be reaped. A start has none:
// an engine that reads a long history is waited for, and a connector's start
// ends by the engine's own limits.
const (
	stopLimit  = 8 * time.Second
	flushLimit = time.Second
	drainLimit = 16 * time.Second
	// answerLimit is how long an answer may come after the engine's own limit.
	answerLimit = 2 * time.Second
	exitLimit   = 5 * time.Second
	reapLimit   = time.Second
)

// Dependencies are what the service needs from its caller.
type Dependencies struct {
	Engines  client.EngineEntry
	Programs client.TunnelPrograms
	Timers   client.Timers
	Now      func() time.Time
}

// Service starts engines.
type Service struct{ deps Dependencies }

// New returns the service over its ports.
func New(deps Dependencies) *Service {
	return &Service{deps: deps}
}

// Host starts the engines of one caller, whose diagnostics go to one writer.
type Host struct {
	s           *Service
	diagnostics client.Diagnostics
}

// For binds where the diagnostics of the engines go.
func For(s *Service, diagnostics client.Diagnostics) Host {
	return Host{s: s, diagnostics: diagnostics}
}

// codeForm is the form of a code an engine gives. Anything else could hold a path.
var codeForm = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// Session is one serving engine. It ends once.
type Session struct {
	engine client.Engine
	timers client.Timers
	now    func() time.Time
	// facts are what the engine was last told, nil while it was told nothing and
	// starts no connector.
	facts *client.HostFacts
}

// Over is closed when the engine's process left.
func (s *Session) Over() <-chan struct{} {
	return s.engine.Exited()
}
