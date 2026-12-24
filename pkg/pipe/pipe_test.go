package pipe

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// pipeWriter returns a connected read descriptor owned by the caller and a
// peer writer the test owns, over the stream kind named by socket.
func pipeWriter(t *testing.T, socket bool) (int, *os.File) {
	t.Helper()
	if socket {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fds[0], os.NewFile(uintptr(fds[1]), "synthetic-peer")
	}
	var fds [2]int
	if err := syscall.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	return fds[0], os.NewFile(uintptr(fds[1]), "synthetic-peer")
}

func send(writer *os.File, payload []byte) chan error {
	written := make(chan error, 1)
	go func() {
		_, writeErr := writer.Write(payload)
		closeErr := writer.Close()
		if writeErr != nil {
			written <- writeErr
		} else {
			written <- closeErr
		}
	}()
	return written
}

func TestReadPipeReturnsTheExactPayload(t *testing.T) {
	for _, socket := range []bool{false, true} {
		fd, writer := pipeWriter(t, socket)
		payload := []byte(`{"synthetic":"payload"}`)
		written := send(writer, payload)
		data, err := ReadPipe(fd, "test-pipe", time.Now().Add(2*time.Second), 64)
		if writeErr := <-written; err != nil || writeErr != nil || !bytes.Equal(data, payload) {
			t.Fatal("transport changed bytes", socket, err, writeErr)
		}
		if syscall.Fstat(fd, &syscall.Stat_t{}) == nil {
			t.Fatal("read descriptor stayed open", socket)
		}
	}
}

func TestReadPipeAcceptsExactlyTheMaximum(t *testing.T) {
	fd, writer := pipeWriter(t, true)
	payload := bytes.Repeat([]byte("x"), 128)
	written := send(writer, payload)
	data, err := ReadPipe(fd, "test-pipe", time.Now().Add(2*time.Second), int64(len(payload)))
	if writeErr := <-written; err != nil || writeErr != nil || !bytes.Equal(data, payload) {
		t.Fatal("maximum-sized stream refused", err, writeErr)
	}
}

func TestReadPipeRefusesOversize(t *testing.T) {
	fd, writer := pipeWriter(t, true)
	written := send(writer, bytes.Repeat([]byte("x"), 129))
	data, err := ReadPipe(fd, "test-pipe", time.Now().Add(2*time.Second), 128)
	<-written // The peer write may observe the expected closed reader.
	if err != io.ErrUnexpectedEOF || data != nil {
		t.Fatal("oversize stream accepted", err)
	}
}

func TestReadPipeRefusesEmptyStream(t *testing.T) {
	fd, writer := pipeWriter(t, false)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadPipe(fd, "test-pipe", time.Now().Add(2*time.Second), 8); err != io.ErrUnexpectedEOF || data != nil {
		t.Fatal("empty stream accepted", err)
	}
}

// The deadline the caller supplies, not a fixed timeout or an early refusal
// during descriptor setup, must end a stream whose peer never reaches EOF.
func TestReadPipeBoundsAMissingEOF(t *testing.T) {
	for _, c := range []struct {
		name    string
		payload []byte
	}{
		{"silent peer", nil},
		{"bytes then silence", []byte(`{"synthetic":"partial"}`)},
	} {
		fd, writer := pipeWriter(t, true)
		if c.payload != nil {
			if _, err := writer.Write(c.payload); err != nil {
				t.Fatal(err)
			}
		}
		const wait = 150 * time.Millisecond
		started := time.Now()
		data, err := ReadPipe(fd, "test-pipe", started.Add(wait), 64)
		elapsed := time.Since(started)
		closeErr := writer.Close()
		if err != io.ErrUnexpectedEOF || data != nil || closeErr != nil {
			t.Fatal(c.name, "missing EOF accepted", err, closeErr)
		}
		if elapsed < wait-30*time.Millisecond || elapsed >= time.Second {
			t.Fatal(c.name, "supplied deadline not honoured", elapsed)
		}
	}
}

func TestReadPipeRefusesAndClosesARegularFile(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "ordinary-file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// The caller hands over ownership, so give it a duplicate to consume.
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := ReadPipe(fd, "test-pipe", time.Now().Add(time.Second), 8); err != io.ErrUnexpectedEOF || data != nil {
		t.Fatal("regular file accepted", err)
	}
	if syscall.Fstat(fd, &syscall.Stat_t{}) == nil {
		t.Fatal("refused descriptor stayed open")
	}
}

func TestReadPipeReportsACloseFailure(t *testing.T) {
	fd, writer := pipeWriter(t, false)
	defer writer.Close()
	if err := syscall.Close(fd); err != nil {
		t.Fatal(err)
	}
	// A descriptor that cannot be inspected is refused, then its close fails.
	if data, err := ReadPipe(fd, "test-pipe", time.Now().Add(time.Second), 8); err != io.ErrClosedPipe || data != nil {
		t.Fatal("close failure not reported", err)
	}
}

// open reports whether fd names an open descriptor.
func open(fd int) bool { return syscall.Fstat(fd, &syscall.Stat_t{}) == nil }

func closeOnExec(t *testing.T, fd int) bool {
	t.Helper()
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	return flags&syscall.FD_CLOEXEC != 0
}

// A claimed descriptor stays open and close-on-exec until its one read, which
// releases it; a later read or close touches no number.
func TestClaimReadsOnceAndReleases(t *testing.T) {
	for _, socket := range []bool{false, true} {
		fd, writer := pipeWriter(t, socket)
		pipe, err := Claim(fd, "test-pipe")
		if err != nil || !open(fd) || !closeOnExec(t, fd) {
			t.Fatal("inherited stream not claimed", socket, err)
		}
		written := send(writer, []byte("payload"))
		data, err := pipe.Read(time.Now().Add(2*time.Second), 64)
		if writeErr := <-written; err != nil || writeErr != nil || string(data) != "payload" || open(fd) {
			t.Fatal("claimed stream not read and released", socket, err, writeErr)
		}
		if data, err := pipe.Read(time.Now().Add(time.Second), 64); data != nil || err != io.ErrClosedPipe {
			t.Fatal("released pipe read again", err)
		}
		if err := pipe.Close(); err != nil {
			t.Fatal("close after read", err)
		}
	}
}

func TestClaimCloseReleasesUnreadOnce(t *testing.T) {
	fd, writer := pipeWriter(t, false)
	defer writer.Close()
	pipe, err := Claim(fd, "test-pipe")
	if err != nil {
		t.Fatal(err)
	}
	if err := pipe.Close(); err != nil || open(fd) {
		t.Fatal("claimed stream not released", err)
	}
	if err := pipe.Close(); err != nil {
		t.Fatal("second close", err)
	}
	if data, err := pipe.Read(time.Now().Add(time.Second), 8); data != nil || err != io.ErrClosedPipe {
		t.Fatal("closed pipe read", err)
	}
}

// A descriptor this process opened carries close-on-exec, so its number was
// not inherited: it is refused and left as it is. A closed number is refused.
func TestClaimRefusesWhatWasNotInherited(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	defer reader.Close()
	raw, err := reader.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Control(func(fd uintptr) {
		if pipe, err := Claim(int(fd), "test-pipe"); pipe != nil || err != io.ErrUnexpectedEOF || !open(int(fd)) {
			t.Error("this process's own descriptor was claimed or closed", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	fd, peer := pipeWriter(t, false)
	defer peer.Close()
	if err := syscall.Close(fd); err != nil {
		t.Fatal(err)
	}
	if pipe, err := Claim(fd, "test-pipe"); pipe != nil || err != io.ErrUnexpectedEOF {
		t.Fatal("closed number claimed", err)
	}
}

func TestClaimRefusesAndClosesAnotherKind(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "ordinary-file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if pipe, err := Claim(fd, "test-pipe"); pipe != nil || err != io.ErrUnexpectedEOF || open(fd) {
		t.Fatal("regular file claimed or left open", err)
	}
}

// Notified, a write to a standard output nobody reads is EPIPE and the process
// goes on. A child does not inherit the signal ignored: it still ends by it.
func TestBrokenPipeIsAnErrorAndNoIgnoredSignal(t *testing.T) {
	const own = "FAROL_TEST_BROKEN_PIPE"
	if os.Getenv(own) != "" {
		defer BrokenPipeIsAnError()()
		if _, err := os.Stdout.Write([]byte("lost")); !errors.Is(err, syscall.EPIPE) {
			os.Exit(3)
		}
		var ended *exec.ExitError
		if err := exec.Command("/bin/sh", "-c", "kill -s PIPE $$").Run(); !errors.As(err, &ended) || ended.Sys().(syscall.WaitStatus).Signal() != syscall.SIGPIPE {
			os.Exit(4)
		}
		os.Exit(0)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer write.Close()
	if err := read.Close(); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestBrokenPipeIsAnErrorAndNoIgnoredSignal$")
	child.Env, child.Stdout = []string{own + "=1"}, write
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
}
