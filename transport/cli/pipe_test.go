package cli

import (
	"bytes"
	"io"
	"os"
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
