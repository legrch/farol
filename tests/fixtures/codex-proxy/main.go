// codex-proxy stands in for `codex app-server proxy --sock <path>` in tests. It
// joins its standard streams to that Unix socket and keeps no state of its own,
// so the server behind the socket outlives every proxy and the engine that
// started it.
package main

import (
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// linger is how long a proxy with a closed stream waits for its owner's SIGTERM.
// Leaving at once would race the signal, and the owner could not prove that the
// child it stopped is the one that exited. It also bounds a proxy whose engine
// is gone.
const linger = 2 * time.Second

func main() {
	if len(os.Args) != 5 || os.Args[1] != "app-server" || os.Args[2] != "proxy" || os.Args[3] != "--sock" {
		os.Exit(64)
	}
	connection, err := net.Dial("unix", os.Args[4])
	if err != nil {
		os.Exit(69)
	}
	// A closed reader ends a copy with an error, not the process with a signal.
	signal.Ignore(syscall.SIGPIPE)
	ended := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(connection, os.Stdin); ended <- struct{}{} }()
	go func() { _, _ = io.Copy(os.Stdout, connection); ended <- struct{}{} }()
	<-ended
	_ = connection.Close()
	_ = os.Stdout.Close()
	time.Sleep(linger)
}
