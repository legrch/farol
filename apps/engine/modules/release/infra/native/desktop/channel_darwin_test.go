//go:build darwin

package desktop

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	desktopapp "github.com/legrch/farol/apps/engine/modules/release/app/services/desktop"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// lifetime-frame.json holds what bindingFrame of
// src/modules/release/infra/native/lifetime.ts wrote for the launch below.
//
// fionread is FIONREAD of <sys/filio.h>, which x/sys/unix does not name here.
const fionread = 0x4004667f

//go:embed testdata/lifetime-frame.json
var desktopFrame []byte

func capturedLaunch() (release.HelperRequest, release.HelperSelfIdentity, time.Time) {
	location, x := "shared", strings.Repeat
	return release.HelperRequest{OperationID: x("0123456789abcdef", 2), Action: "apply", InstallLocation: &location,
		Source: release.HelperBuild{Digest: x("a", 64), Version: "0.5.35", BuildID: x("c", 64)}, Target: release.HelperBuild{Digest: x("b", 64), Version: "0.5.36-beta.1", BuildID: x("d", 64)},
		PID: 4321, ProcessStart: "Sat Dec 27 10:11:12 2026"}, release.HelperSelfIdentity{PID: 5432, ProcessStart: "Sat Dec 27 10:12:13 2026"}, time.UnixMilli(4102444800123)
}

func TestBindingFrameIsTheFrameOfTheDesktop(t *testing.T) {
	var captured struct{ Frame string }
	if err := json.Unmarshal(desktopFrame, &captured); err != nil {
		t.Fatal(err)
	}
	request, helper, until := capturedLaunch()
	got, err := bindingFrame(request, helper, until)
	if err != nil || string(got) != captured.Frame {
		t.Fatalf("%v\n got %s\nwant %s", err, got, captured.Frame)
	}
	if _, err := parse(got[:len(got)-1], 4321, until.UnixMilli()-1, desktopapp.Valid); err != nil {
		t.Fatal("the launcher does not read it", err)
	}
	request.InstallLocation = nil
	if got, err := bindingFrame(request, helper, until); err != nil || !bytes.Contains(got, []byte(`"installLocation":"legacy"`)) {
		t.Fatal(string(got), err)
	}
	request.ProcessStart = strings.Repeat("x", frameLimit)
	if _, err := bindingFrame(request, helper, until); !errors.Is(err, errChannelInvalid) {
		t.Fatal(err)
	}
}

// ends is a channel and the launcher's side of its two pipes.
type ends struct {
	channel *Channel
	frames  *os.File
	echo    *os.File
}

func newEnds(t *testing.T) ends {
	t.Helper()
	frames, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	receive, echo, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	e := ends{NewChannel(send, receive), frames, echo}
	if !e.channel.Available() {
		t.Fatal("no channel over two pipes")
	}
	t.Cleanup(func() {
		frames.Close()
		echo.Close()
		e.channel.busy.Lock()
		e.channel.end()
		e.channel.busy.Unlock()
	})
	return e
}

func (e ends) retain(t *testing.T, limit time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	request, helper, _ := capturedLaunch()
	return e.channel.Retain(ctx, request, helper)
}

func TestChannelRetainsOnTheExactEchoOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		echo func(line []byte) [][]byte
		good bool
	}{
		{"exact", func(l []byte) [][]byte { return [][]byte{l} }, true},
		{"in pieces", func(l []byte) [][]byte { return [][]byte{l[:1], l[1:600], l[600:]} }, true},
		{"other byte", func(l []byte) [][]byte { return [][]byte{bytes.Replace(l, []byte("5432"), []byte("5433"), 1)} }, false},
		{"no newline", func(l []byte) [][]byte { return [][]byte{l[:len(l)-1]} }, false},
		{"other end", func(l []byte) [][]byte { return [][]byte{append(bytes.Clone(l[:len(l)-1]), '\r')} }, false},
		{"one byte more", func(l []byte) [][]byte { return [][]byte{append(bytes.Clone(l), '\n')} }, false},
		{"twice", func(l []byte) [][]byte { return [][]byte{append(bytes.Clone(l), l...)} }, false},
		{"half", func(l []byte) [][]byte { return [][]byte{l[:len(l)/2]} }, false},
		{"something before", func(l []byte) [][]byte { return [][]byte{append([]byte("x"), l...)} }, false},
		{"nothing", func([]byte) [][]byte { return nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnds(t)
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				line, err := bufio.NewReader(e.frames).ReadBytes('\n')
				if err != nil {
					return
				}
				for _, piece := range tc.echo(line) {
					_, _ = e.echo.Write(piece)
					time.Sleep(5 * time.Millisecond)
				}
			}()
			err := e.retain(t, 500*time.Millisecond)
			<-finished
			if tc.good != (err == nil) || !tc.good && !errors.Is(err, errChannelUnknown) || e.channel.Available() != tc.good {
				t.Fatalf("%v, available %v", err, e.channel.Available())
			}
			if tc.good {
				return
			}
			if err := e.retain(t, time.Second); !errors.Is(err, errChannelUnavailable) {
				t.Fatal("tried again", err)
			}
			// The launcher sees the end, and no second frame.
			_ = e.frames.SetReadDeadline(time.Now().Add(time.Second))
			if n, err := e.frames.Read(make([]byte, 1)); n != 0 || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("still open", n, err)
			}
		})
	}
}

func TestChannelEndsWithTheLauncher(t *testing.T) {
	for name, strike := range map[string]func(ends){
		"frames closed": func(e ends) { e.frames.Close() },
		"echo closed":   func(e ends) { e.echo.Close() },
		"unasked word":  func(e ends) { _, _ = e.echo.WriteString("x") },
	} {
		t.Run(name, func(t *testing.T) {
			e, asked := newEnds(t), newEnds(t)
			strike(e)
			strike(asked)
			if e.channel.Available() || e.channel.Available() {
				t.Error("available")
			}
			if err := asked.retain(t, time.Second); !errors.Is(err, errChannelUnavailable) {
				t.Error(err)
			}
		})
	}
	t.Run("while it reads", func(t *testing.T) {
		e := newEnds(t)
		go func() { _, _ = bufio.NewReader(e.frames).ReadBytes('\n'); e.echo.Close() }()
		if err := e.retain(t, 5*time.Second); !errors.Is(err, errChannelUnknown) || e.channel.Available() {
			t.Fatal(err)
		}
	})
}

func TestChannelStopsWithItsCaller(t *testing.T) {
	e := newEnds(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	go func() { _, _ = bufio.NewReader(e.frames).ReadBytes('\n'); cancel() }()
	request, helper, _ := capturedLaunch()
	began := time.Now()
	if err := e.channel.Retain(ctx, request, helper); !errors.Is(err, errChannelUnknown) || time.Since(began) > 5*time.Second || e.channel.Available() {
		t.Fatal(err, time.Since(began))
	}
	// Whoever is late, or gives no deadline, wrote nothing and ends nothing.
	fresh := newEnds(t)
	if err := fresh.channel.Retain(t.Context(), request, helper); !errors.Is(err, errChannelUnavailable) || !fresh.channel.Available() {
		t.Fatal(err)
	}
	if err := fresh.retain(t, -time.Second); !errors.Is(err, errChannelUnavailable) || !fresh.channel.Available() {
		t.Fatal(err)
	}
	_ = fresh.frames.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if n, _ := fresh.frames.Read(make([]byte, 1)); n != 0 {
		t.Fatal("wrote a frame without a deadline")
	}
}

// The pipe has room for a part of the frame only, so the write takes several
// steps, and other callers push in while it is half done.
func TestChannelWritesOneWholeFrameAtATime(t *testing.T) {
	e := newEnds(t)
	raw, err := e.channel.send.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	filled := 0
	if err := raw.Control(func(fd uintptr) {
		for {
			n, err := unix.Write(int(fd), []byte{'.'})
			if err != nil {
				return
			}
			filled += n
		}
	}); err != nil {
		t.Fatal(err)
	}
	// macOS reports room to a writer from PIPE_BUF free bytes on, and writes a
	// part only of what is larger than that.
	const room = 512
	request, helper, _ := capturedLaunch()
	sample, err := bindingFrame(request, helper, time.Now())
	if err != nil || len(sample) <= 600 || filled <= room {
		t.Fatal(len(sample), filled, err)
	}
	// Not through Fd, which would take the deadlines of this end away.
	reading, err := e.frames.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	queued := func() (n int) {
		var failed error
		if err := reading.Control(func(fd uintptr) { n, failed = unix.IoctlGetInt(int(fd), fionread) }); err != nil || failed != nil {
			t.Fatal(err, failed)
		}
		return n
	}
	// take consumes exactly n bytes: a buffered reader would free more room.
	take := func(n int) []byte {
		t.Helper()
		data := make([]byte, n)
		_ = e.frames.SetReadDeadline(time.Now().Add(5 * time.Second))
		if got, err := io.ReadFull(e.frames, data); err != nil {
			t.Fatalf("%d of %d bytes: %v", got, n, err)
		}
		return data
	}
	result := make(chan error, 1)
	until := time.Now().Add(5 * time.Second)
	await := func(what string, done func() bool) {
		t.Helper()
		for !done() {
			if time.Now().After(until) {
				t.Fatal("never " + what)
			}
			time.Sleep(time.Millisecond)
		}
	}
	go func() { result <- e.retain(t, 10*time.Second) }()
	await("busy", func() bool {
		if !e.channel.busy.TryLock() {
			return true
		}
		e.channel.busy.Unlock()
		return false
	})
	take(room)
	await("full again", func() bool { return queued() == filled })
	// A prefix of the frame is in the pipe and the rest is pending.
	select {
	case err := <-result:
		t.Fatal("finished with a part of the frame", err)
	case <-time.After(20 * time.Millisecond):
	}
	refused := 0
	push := func() {
		if err := e.retain(t, time.Second); errors.Is(err, errChannelUnavailable) {
			refused++
		}
		if e.channel.Available() {
			t.Error("available while it is busy")
		}
	}
	push()
	take(filled - room)
	push()
	line := take(len(sample))
	push()
	if _, err := parse(line[:len(line)-1], 4321, time.Now().UnixMilli(), desktopapp.Valid); err != nil || line[len(line)-1] != '\n' {
		t.Fatalf("not one whole frame: %v %q", err, line)
	}
	if _, err := e.echo.Write(line); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil || refused != 3 || !e.channel.Available() {
		t.Fatal(err, refused)
	}
	_ = e.frames.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if n, err := e.frames.Read(make([]byte, 1)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("a second frame", n, err)
	}
}

func TestChannelAdmitsTwoPipesOnly(t *testing.T) {
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		return r, w
	}
	plain := func(access int) *os.File {
		f, err := os.OpenFile(filepath.Join(t.TempDir(), "file"), os.O_CREATE|access, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	receive, _ := pipe()
	_, send := pipe()
	paired, _ := pipe()
	closed, _ := pipe()
	closed.Close()
	wrongReceive, wrongSend := pipe()
	for name, files := range map[string][2]*os.File{
		"none": {}, "no receiver": {send, nil}, "no sender": {nil, receive},
		"files": {plain(os.O_RDWR), plain(os.O_RDWR)}, "file for a sender": {plain(os.O_WRONLY), paired}, "closed": {nil, closed}, "swapped": {wrongReceive, wrongSend},
	} {
		c := NewChannel(files[0], files[1])
		if c.Available() || c.send != nil || c.receive != nil {
			t.Errorf("%s: available", name)
		}
		request, helper, _ := capturedLaunch()
		if err := c.Retain(t.Context(), request, helper); !errors.Is(err, errChannelUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
		for _, file := range files {
			if file != nil && file.Close() == nil {
				t.Errorf("%s: left a descriptor open", name)
			}
		}
	}
	var none *Channel
	if none.Available() || none.Retain(t.Context(), release.HelperRequest{}, release.HelperSelfIdentity{}) == nil {
		t.Error("no channel is available")
	}
}
