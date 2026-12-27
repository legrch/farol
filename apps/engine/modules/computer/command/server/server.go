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
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/netgex/command"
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

// New returns the command. Its arguments are exactly --launch-contract and the
// file. It exits 0 when it left the engine, or lost nothing by not leaving, and
// else 1.
func New(service *dispatch.Service) command.Command {
	return command.Command{Name: Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		// A client that is gone fails a write; it does not end the process
		// before it has left the engine.
		defer pipe.BrokenPipeIsAnError()()
		if len(args) != 2 || args[0] != "--launch-contract" || args[1] == "" {
			_, _ = io.WriteString(diagnostics, wordsUnstarted)
			return 1
		}
		started, err := service.Start(context.Background(), dispatch.StartCommand{File: args[1]})
		if err != nil {
			_, _ = io.WriteString(diagnostics, wordsUnstarted)
			return 1
		}
		// Each signal ends the server once; again it ends the process.
		ended := make(chan struct{}, 2)
		defer once(syscall.SIGINT, ended)()
		defer once(syscall.SIGTERM, ended)()
		return serve(started.Session, ended, in, out, diagnostics)
	}}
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
	session     *dispatch.Session
	queue       *queue
	diagnostics io.Writer

	mu       sync.Mutex
	protocol *protocol
	// closed drops every further message.
	closed bool
	// calls are the latest calls by request ID, waiting those not yet started.
	calls    map[string]*dispatch.Call
	waiting  []func()
	handlers sync.WaitGroup
}

func serve(session *dispatch.Session, signalled <-chan struct{}, in io.ReadCloser, out io.Writer, diagnostics io.Writer) int {
	s := &server{session: session, diagnostics: diagnostics, calls: map[string]*dispatch.Call{}}
	s.queue = newQueue(out, s.broken)
	tools := session.Tools()
	s.protocol = &protocol{schemas: newSchemas(), tools: names(tools), listed: listed(tools),
		send: func(line string) { s.queue.put([]byte(line)) }, trouble: s.trouble, call: s.call, cancel: s.cancel}
	drained := make(chan struct{})
	go s.read(newReader(in, maximumLine), drained)
	select {
	case <-drained:
	case <-signalled:
	case <-session.Over():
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
	s.queue.close()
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
	s.queue.flush(flushWithin)
	_ = in.Close()
	return code
}

// read takes lines until the input ends or cannot be told apart any more.
func (s *server) read(lines *reader, drained chan<- struct{}) {
	var end sync.Once
	finish := func() { end.Do(func() { close(drained) }) }
	defer finish()
	for {
		line, long, err := lines.next()
		if err != nil {
			s.start()
			return
		}
		if long == nil {
			s.take(line)
		} else if id, ok := long.id(); ok {
			s.queue.put([]byte(failed(id, invalidRequest, "The request is larger than 10 MiB.", "")))
		} else {
			// Its client waits for an answer that nobody can address.
			s.start()
			finish()
		}
		// A call starts when what came with it was read: a cancellation there
		// still comes before it.
		if !lines.more() {
			s.start()
		}
	}
}

func (s *server) take(line []byte) {
	m := read(line)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.protocol.take(m)
	}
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

func (s *server) call(id, name string, arguments []byte, stamped bool) {
	call := s.session.Enter(requestID(), name, arguments)
	s.calls[id] = call
	s.handlers.Add(1)
	s.waiting = append(s.waiting, func() {
		defer s.handlers.Done()
		result := call.Run()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.calls[id] == call {
			delete(s.calls, id)
		}
		// Nobody waits for the answer of a cancelled request.
		if !call.Cancelled() {
			s.protocol.result(id, shown(result, stamped))
		}
		call.Cancel()
	})
}

func (s *server) cancel(id string) {
	if call := s.calls[id]; call != nil {
		call.Cancel()
	}
}

// broken stops serving a client that takes no more answers. The process still
// waits for the end of its input.
func (s *server) broken() {
	s.trouble()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

func (s *server) trouble() { s.say(wordsTrouble) }

func (s *server) say(words string) { _, _ = io.WriteString(s.diagnostics, words) }

// shown is the result of one call: the same document as text and as structured
// content, for a client reads either.
func shown(result capability.ToolResult, stamped bool) string {
	words := result.Problem
	if words == "" {
		words = string(result.Body)
	}
	out := append([]byte(`{"content":[{"type":"text","text":`), quote(nil, words)...)
	out = append(out, `}]`...)
	if result.Problem == "" {
		out = append(append(out, `,"structuredContent":`...), result.Body...)
	}
	if result.Failed || result.Problem != "" {
		out = append(out, `,"isError":true`...)
	}
	if stamped {
		out = append(out, stamp(false)...)
	}
	return string(append(out, '}'))
}

func failed(id string, code int, words, data string) string {
	if data != "" {
		data = `,"data":` + data
	}
	return `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":` + strconv.Itoa(code) + `,"message":` + string(quote(nil, words)) + data + `}}`
}

func names(tools []capability.Tool) []string {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return names
}

func listed(tools []capability.Tool) string {
	out := []byte{'['}
	for i, tool := range tools {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, tool.Definition...)
	}
	return string(append(out, ']'))
}

// requestID is a random UUID, which the tools show to the client.
func requestID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}
