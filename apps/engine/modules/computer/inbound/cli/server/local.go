package server

import (
	"context"
	"io"
	"syscall"

	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
)

// Local serves one local Claude client. A failed launch is reported on its
// initialize request, even when the engine is absent.
func Local(opener *dispatchcap.Capability, in io.ReadCloser, out io.Writer, diagnostics io.Writer) int {
	// Each signal ends the server once; again it ends the process.
	ended := make(chan struct{}, 2)
	defer once(syscall.SIGINT, ended)()
	defer once(syscall.SIGTERM, ended)()
	session, err := opener.OpenLocal(context.Background())
	if err == nil {
		return serve(session, ended, in, out, diagnostics)
	}
	return unavailable(ended, in, out, diagnostics)
}

func unavailable(signalled <-chan struct{}, in io.ReadCloser, out io.Writer, diagnostics io.Writer) int {
	s := &server{
		unavailable: true,
		diagnostics: diagnostics,
	}
	stopped := make(chan struct{}, 2)
	stop := func() { stopped <- struct{}{} }
	s.queue = newQueue(out, stop, stop)
	// Keep the usual protocol before initialize, with no tools to run.
	s.protocol = &protocol{
		schemas: newSchemas(),
		listed:  `{"tools":[]}`,
		send:    func(line string, lost func()) { s.queue.put([]byte(line), lost) },
		trouble: s.trouble,
		call:    func(id, name string, arguments []byte, current bool) { s.refuse(id) },
		cancel:  func(string) {},
	}
	drained := make(chan struct{})
	go s.read(newReader(in, maximumLine), drained)
	select {
	case <-drained:
	case <-signalled:
	case <-stopped:
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.queue.flush(flushWithin)
	_ = in.Close()
	return 1
}

func (s *server) refuse(id string) {
	s.protocol.fail(id, -32002, "Farol is unavailable. Open Farol and allow Claude in Settings → Claude.", `{"code":"CLAUDE_LAUNCH_UNAVAILABLE"}`, nil)
}
