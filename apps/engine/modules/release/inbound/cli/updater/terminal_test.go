package updater

import (
	"bytes"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A buffer receives the line in one Write.
func TestWriteToABuffer(t *testing.T) {
	var out bytes.Buffer
	write(&out, []byte("{}\n"))
	if out.String() != "{}\n" {
		t.Fatal(out.String())
	}
}

func TestWriteIsOneNonBlockingWrite(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	read, w := os.NewFile(uintptr(fds[0]), "r"), os.NewFile(uintptr(fds[1]), "w")
	defer read.Close()
	defer w.Close()
	line := []byte("{\"phase\": \"verified\"}\n")
	write(w, line)
	got := make([]byte, 64)
	n, err := read.Read(got)
	if err != nil || !bytes.Equal(got[:n], line) {
		t.Fatal("line not delivered once", n, err)
	}
	flags, err := unix.FcntlInt(uintptr(fds[1]), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_NONBLOCK == 0 {
		t.Fatal("terminal write did not use non-blocking semantics", flags, err)
	}
	// A full pipe must neither block nor retry: the line is dropped.
	filler := bytes.Repeat([]byte{'x'}, 4096)
	for {
		if _, err := unix.Write(fds[1], filler); err != nil {
			break
		}
	}
	done := make(chan struct{})
	go func() { write(w, line); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("terminal write blocked on a full pipe")
	}
}

func TestWriteIgnoresAVanishedObserver(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	if err := unix.Close(fds[0]); err != nil {
		t.Fatal(err)
	}
	w := os.NewFile(uintptr(fds[1]), "w")
	defer w.Close()
	write(w, []byte("{}\n")) // EPIPE must neither panic nor kill the process.
}
