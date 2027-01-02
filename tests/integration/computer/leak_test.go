//go:build darwin || linux

package computer_test

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// descriptors counts the open files of this process.
func descriptors(t *testing.T) int {
	t.Helper()
	open, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(open)
}

// serveOnce runs the Go server in this process, over the real socket client,
// through one effect and the end of its input.
func serveOnce(t *testing.T) {
	t.Helper()
	listener, file := publish(t)
	defer listener.Close()
	r := &run{t: t}
	r.changed = sync.NewCond(&r.mu)
	r.engine = &engine{
		t:       t,
		run:     r,
		held:    make(chan struct{}),
		stopped: make(chan struct{}),
		done:    make(chan struct{}),
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		conn, err := listener.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		r.engine.conn = conn
		r.engine.serve()
	}()
	in, stdin, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	answers := make(chan []byte, 1)
	go func() { data, _ := io.ReadAll(stdout); answers <- data }()
	if _, err := io.WriteString(stdin, initialize+"\n"+effect("1", "o1", "a")+"\n"); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	var diagnostics bytes.Buffer
	code := goServer().Run([]string{"--launch-contract", file}, in, out, &diagnostics)
	_ = out.Close()
	if got := <-answers; code != 0 || bytes.Count(got, []byte("\n")) != 2 || !strings.HasPrefix(diagnostics.String(), "FAROL_MCP_GO_DRAIN:") {
		t.Fatal(code, string(got), diagnostics.String())
	}
	_ = stdout.Close()
	<-served
	r.engine.work.Wait() // the end of the connection freed the read it held
}

func TestAServerLeavesNoGoroutineAndNoDescriptor(t *testing.T) {
	serveOnce(t) // what the runtime opens once stays
	goroutines, files := runtime.NumGoroutine(), descriptors(t)
	for range 5 {
		serveOnce(t)
	}
	// What has signalled its end may still be returning.
	for deadline := time.Now().Add(patience); runtime.NumGoroutine() > goroutines; runtime.Gosched() {
		if time.Now().After(deadline) {
			stacks := make([]byte, 1<<20)
			t.Fatalf("%d goroutines, then more\n%s", goroutines, stacks[:runtime.Stack(stacks, true)])
		}
	}
	if now := descriptors(t); now > files {
		t.Fatal("descriptors", files, now)
	}
}
