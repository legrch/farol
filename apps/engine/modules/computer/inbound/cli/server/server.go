// Package server is the command that serves the Computer tools to a client of
// the Model Context Protocol on the streams of the process: one JSON-RPC message
// a line. It owns the protocol, the streams and the exit; the dispatch service
// owns the connection to the engine and what a call's outcome counts as.
//
// It takes the place of a JavaScript server and answers byte for byte as that
// one did, protocol library included.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/legrch/netgex/command"

	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/pkg/pipe"
)

// Name is the exact first argument that selects the command.
const Name = "computer-mcp"

// Diagnostics are fixed words: never a token, a path or what a tool said.
const (
	wordsUnstarted  = "Farol Computer MCP failed to start.\n"
	wordsTrouble    = "Farol Go Computer MCP transport failed.\n"
	wordsUnverified = "Farol Go Computer MCP shutdown unverified.\n"
	wordsDrained    = `FAROL_MCP_GO_DRAIN:{"schema":1,"drained":true,"effectsUnresolved":%t}` + "\n"
)

// flushWithin is how long the exit waits for a slow reader of stdout.
const flushWithin = time.Second

// New returns the command for a launch contract or a local Claude client.
func New(opener *dispatchcap.Capability) command.Command {
	return command.Command{
		Name: Name,
		Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			// A client that is gone fails a write; it does not end the process
			// before it has left the engine.
			defer pipe.BrokenPipeIsAnError()()
			if len(args) == 2 && args[0] == "--local" && args[1] == "claude" {
				return Local(opener, in, out, diagnostics)
			}
			if len(args) != 2 || args[0] != "--launch-contract" ||
				args[1] == "" || args[1] == "--local" || args[1] == "--launch-contract" {
				_, _ = io.WriteString(diagnostics, wordsUnstarted)
				return 1
			}
			session, err := opener.Open(context.Background(), args[1])
			if err != nil {
				_, _ = io.WriteString(diagnostics, wordsUnstarted)
				return 1
			}
			// Each signal ends the server once; again it ends the process.
			ended := make(chan struct{}, 2)
			defer once(syscall.SIGINT, ended)()
			defer once(syscall.SIGTERM, ended)()
			return serve(session, ended, in, out, diagnostics)
		},
	}
}

// once passes one signal on and then restores what the signal did before.
func once(wanted os.Signal, ended chan<- struct{}) (stop func()) {
	got, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(got, wanted)
	go func() {
		select {
		case <-got:
			signal.Stop(got)
			ended <- struct{}{}
		case <-done:
		}
	}()
	return func() {
		signal.Stop(got)
		close(done)
	}
}

// server is one client's connection.
type server struct {
	session     *dispatchcap.Session
	unavailable bool
	queue       *queue
	diagnostics io.Writer

	mu       sync.Mutex
	protocol *protocol
	// closed drops every further message.
	closed bool
	// calls are the latest calls by request ID, waiting those not yet started.
	calls    map[string]*dispatchcap.Call
	waiting  []func()
	handlers sync.WaitGroup
}

func serve(session *dispatchcap.Session, signalled <-chan struct{}, in io.ReadCloser, out io.Writer, diagnostics io.Writer) int {
	s := &server{
		session:     session,
		diagnostics: diagnostics,
		calls:       map[string]*dispatchcap.Call{},
	}
	full := make(chan struct{})
	// Put runs under the server's lock, so this takes none.
	s.queue = newQueue(out, s.broken, func() {
		s.trouble()
		close(full)
	})
	s.protocol = &protocol{
		schemas: newSchemas(),
		listed:  string(session.Tools()),
		send:    func(line string, lost func()) { s.queue.put([]byte(line), lost) },
		trouble: s.trouble,
		call:    s.call,
		cancel:  s.cancel,
	}
	drained := make(chan struct{})
	go s.read(newReader(in, maximumLine), drained)
	select {
	case <-drained:
	case <-signalled:
	case <-session.Over():
	case <-full:
	}
	return s.close(in)
}

// close answers what is under way, then stops talking to the client, then
// leaves the engine.
func (s *server) close(in io.Closer) int {
	s.session.Answer()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.handlers.Wait()
	s.mu.Lock()
	s.protocol.end()
	s.mu.Unlock()
	// The leave says which effects have no known outcome, those whose answer the
	// client did not get among them, so the answers go out first. That the stream
	// took one is the most this process can know, not that the client read it.
	s.queue.close()
	s.queue.flush(flushWithin)
	departure := s.session.Leave()
	code := 0
	switch {
	case !departure.Verified:
		s.say(wordsUnverified)
		code = 1
	case departure.Left:
		s.say(fmt.Sprintf(wordsDrained, departure.Unresolved))
	}
	if departure.Lost {
		code = 1
	}
	_ = in.Close()
	return code
}

// read takes lines until the input ends or cannot be told apart any more.
func (s *server) read(lines *reader, drained chan<- struct{}) {
	defer close(drained)
	for {
		line, long, err := lines.next()
		if err != nil {
			s.start()
			return
		}
		if long == nil {
			if !s.take(line) {
				return
			}
		} else if id, ok := long.id(); ok {
			s.queue.put([]byte(failed(id, invalidRequest, "The request is larger than 10 MiB.", "")), nil)
		} else {
			// Its client waits for an answer that nobody can address. Nothing
			// after it is taken, not even what came in the same read.
			s.start()
			return
		}
		// A call starts when what came with it was read: a cancellation there
		// still comes before it.
		if !lines.more() {
			s.start()
		}
	}
}

func (s *server) take(line []byte) bool {
	m := read(line)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		// A running session still drains its input after a failed write.
		return !s.unavailable
	}
	if s.unavailable && m.kind == request && m.method == "initialize" {
		s.refuse(m.id)
		return false
	}
	s.protocol.take(m)
	return true
}

// start runs the calls that were read. Each was entered when it was read.
func (s *server) start() {
	s.mu.Lock()
	waiting := s.waiting
	s.waiting = nil
	s.mu.Unlock()
	for _, run := range waiting {
		go run()
	}
}

func (s *server) call(id, name string, arguments []byte, current bool) {
	call := s.session.Enter(name, arguments)
	s.calls[id] = call
	s.handlers.Add(1)
	s.waiting = append(s.waiting, func() {
		defer s.handlers.Done()
		result, err := call.Run()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.calls[id] == call {
			delete(s.calls, id)
		}
		// Nobody waits for the answer of a cancelled request.
		switch {
		case call.Cancelled():
			call.Undelivered()
		case errors.Is(err, capabilityport.ErrUnknownTool):
			s.protocol.fail(id, invalidParams, "Tool "+name+" not found", "", call.Undelivered)
		case errors.Is(err, capabilityport.ErrArguments):
			s.protocol.fail(id, invalidParams, "Invalid tools/call request: the arguments are not a JSON object", "", call.Undelivered)
		case err != nil:
			s.protocol.fail(id, internalError, "Internal error", "", call.Undelivered)
		case current:
			s.protocol.result(id, stamped(string(result), false), call.Undelivered)
		default:
			s.protocol.result(id, string(result), call.Undelivered)
		}
		call.Cancel()
	})
}

func (s *server) cancel(id string) {
	if call := s.calls[id]; call != nil {
		call.Cancel()
	}
}

// broken stops serving a client that takes no more answers, and says so once no
// further call can start. The process still waits for the end of its input.
func (s *server) broken() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.trouble()
}

func (s *server) trouble() {
	s.say(wordsTrouble)
}

func (s *server) say(words string) {
	_, _ = io.WriteString(s.diagnostics, words)
}

func failed(id string, code int, words, data string) string {
	if data != "" {
		data = `,"data":` + data
	}
	return `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":` + strconv.Itoa(code) + `,"message":` + string(quote(nil, words)) + data + `}}`
}
