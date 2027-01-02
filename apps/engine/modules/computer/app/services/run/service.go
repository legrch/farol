package run

import (
	"regexp"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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

// Deps are what the service needs from its caller.
type Deps struct {
	Engines  clientport.EngineEntry
	Programs clientport.TunnelPrograms
	Timers   clientport.Timers
	Now      func() time.Time
}

// Service starts engines.
type Service struct {
	deps Deps
}

// New returns the service over its ports.
func New(deps Deps) *Service {
	return &Service{deps: deps}
}

// Host starts the engines of one caller, whose diagnostics go to one writer.
type Host struct {
	s           *Service
	diagnostics clientport.Diagnostics
}

// For binds where the diagnostics of the engines go.
func For(s *Service, diagnostics clientport.Diagnostics) Host {
	return Host{
		s:           s,
		diagnostics: diagnostics,
	}
}

// codeForm is the form of a code an engine gives. Anything else could hold a path.
var codeForm = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// Session is one serving engine. It ends once.
type Session struct {
	engine clientport.Engine
	timers clientport.Timers
	now    func() time.Time
	// facts are what the engine was last told, nil while it was told nothing and
	// starts no connector.
	facts *clientport.HostFacts
}

// Over is closed when the engine's process left.
func (s *Session) Over() <-chan struct{} {
	return s.engine.Exited()
}

// departure is how an engine left once its input ended.
type departure int

const (
	// clean: by itself with success.
	clean departure = iota
	// failed: by itself, with another exit code or by a signal.
	failed
	// forced: it was killed at the limit, and may not even be gone.
	forced
)

// leave ends the engine's input and waits for it, and kills it at the limit.
func (s *Session) leave() departure {
	s.engine.CloseInput()
	if s.exited(exitLimit) {
		if exit := s.engine.Exit(); exit.Code != 0 || exit.Signalled {
			return failed
		}
		return clean
	}
	s.engine.Kill()
	s.exited(reapLimit)
	return forced
}

// exited waits for the engine to leave for at most limit.
func (s *Session) exited(limit time.Duration) bool {
	expired, stop := s.timers.Timer(limit)
	defer stop()
	select {
	case <-s.engine.Exited():
		return true
	case <-expired:
		return false
	}
}
