package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/clock"
)

type output struct {
	io.Writer
}

func (output) Close() error {
	return nil
}

func unavailableLine(id string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":-32002,"message":"Farol is unavailable. Open Farol and allow Claude in Settings → Claude.","data":{"code":"CLAUDE_LAUNCH_UNAVAILABLE"}}}` + "\n"
}

func TestLocalRefusalAnswersOnlyTheFirstInitialize(t *testing.T) {
	for _, id := range []string{"17", `"client\"id"`} {
		input := strings.Join([]string{
			said("", "notifications/initialized", ""),
			"{bad",
			said(id, "initialize", ""),
			said("2", "initialize", ""),
			said("3", "tools/call", `"name":"a"`), "",
		}, "\n")
		var out, diagnostics bytes.Buffer
		code := newEngine().run([]string{"--local", "claude"}, io.NopCloser(strings.NewReader(input)), output{&out}, &diagnostics)
		if code != 1 || out.String() != unavailableLine(id) || diagnostics.Len() != 0 {
			t.Errorf("id %s: exit %d, stdout %q, stderr %q", id, code, out.String(), diagnostics.String())
		}
	}
}

func TestLocalRefusalKeepsTheTransportDiagnosticForAForeignMessage(t *testing.T) {
	var out, diagnostics bytes.Buffer
	in := io.NopCloser(strings.NewReader("{}\n" + said("1", "initialize", "") + "\n"))
	code := newEngine().run([]string{"--local", "claude"}, in, output{&out}, &diagnostics)
	if code != 1 || out.String() != unavailableLine("1") || diagnostics.String() != wordsTrouble {
		t.Fatal(code, out.String(), diagnostics.String())
	}
}

func TestLocalRefusalStopsAtEndOfInput(t *testing.T) {
	var out, diagnostics bytes.Buffer
	in := io.NopCloser(strings.NewReader(said("1", "initialize", "")))
	code := newEngine().run([]string{"--local", "claude"}, in, output{&out}, &diagnostics)
	if code != 1 || out.Len() != 0 || diagnostics.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
}

func TestLocalArgumentsAreExact(t *testing.T) {
	for _, args := range [][]string{
		{"--local"}, {"--local", ""}, {"--local", "chatgpt"}, {"--local", "Claude"},
		{"--local=claude"}, {"--local", "claude", "extra"}, {"--local", "claude", "--local", "claude"},
		{"--launch-contract", "file", "--launch-contract", "file"},
		{"--local", "claude", "--launch-contract", "file"}, {"--launch-contract", "file", "--local", "claude"},
		{"--launch-contract", "--local"}, {"--launch-contract", "--launch-contract"},
	} {
		var out, diagnostics bytes.Buffer
		in := io.NopCloser(strings.NewReader(said("1", "initialize", "") + "\n"))
		code := newEngine().run(args, in, output{&out}, &diagnostics)
		if code != 1 || out.Len() != 0 || diagnostics.String() != wordsUnstarted {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out.String(), diagnostics.String())
		}
	}
}

func TestLocalRefusalStopsOnBrokenOutput(t *testing.T) {
	in, stdin := io.Pipe()
	defer stdin.Close()
	calls := 0
	out := writes(func([]byte) (int, error) {
		calls++
		return 0, io.ErrClosedPipe
	})
	var diagnostics bytes.Buffer
	done := make(chan int, 1)
	go func() {
		defer in.Close()
		done <- newEngine().run([]string{"--local", "claude"}, in, output{out}, &diagnostics)
	}()
	if _, err := io.WriteString(stdin, said("1", "ping", "")+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 1 || calls != 1 || diagnostics.Len() != 0 {
			t.Fatal(code, calls, diagnostics.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting on stdin after stdout broke")
	}
}

type localEngine struct {
	*engine
	repoport.ClaudeLaunch
	loaded  int
	current int
	digest  string
}

func (e *localEngine) Load(file string) (clientport.MemberLaunch, error) {
	e.loaded++
	if file != "/run/computer-go-launch.json" {
		return clientport.MemberLaunch{}, errors.New("wrong file")
	}
	launch := clientport.MemberLaunch{
		SHA256:        strings.Repeat("a", 64),
		LifecycleRoot: "/local",
	}
	launch.Opened.Endpoint.Binding.RuntimeID = "runtime"
	launch.Opened.Endpoint.Binding.ConnectorGeneration = "1"
	return launch, nil
}

func (e *localEngine) Read(context.Context) (*claude.Launch, error) {
	e.current++
	return &claude.Launch{
		File:       "/run/computer-go-launch.json",
		SHA256:     strings.Repeat("a", 64),
		RuntimeID:  "runtime",
		Generation: 1,
	}, nil
}

func (e *localEngine) Open(context.Context, connector.Endpoint) (clientport.Member, error) {
	return e, nil
}

func (e *localEngine) Join(_ context.Context, digest string) error {
	e.digest = digest
	return e.fails
}

func (e *localEngine) opener(t *testing.T) *dispatchcap.Capability {
	t.Helper()
	opener, err := dispatchcap.New(dispatchcap.Deps{
		Entry:       e,
		Current:     e,
		Root:        "/local",
		Tools:       tools{engine: e.engine},
		Timers:      clock.System{},
		WithTimeout: context.WithTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	return opener
}

func TestLocalLaunchServesACallFromThePublishedFile(t *testing.T) {
	e := &localEngine{engine: newEngine()}
	close(e.held)
	var out, diagnostics bytes.Buffer
	in := io.NopCloser(strings.NewReader(said("1", "tools/call", `"name":"a","arguments":{"n":1}`) + "\n"))
	code := New(e.opener(t)).Run([]string{"--local", "claude"}, in, output{&out}, &diagnostics)
	const want = `{"result":{"status":"ok","asked":"{\"n\":1}"},"jsonrpc":"2.0","id":1}` + "\n"
	if code != 0 || out.String() != want || diagnostics.String() != fmt.Sprintf(wordsDrained, false) {
		t.Fatal(code, out.String(), diagnostics.String())
	}
	if e.loaded != 1 || e.current != 2 || e.digest != strings.Repeat("a", 64) || len(e.begun) != 1 {
		t.Fatal(e.loaded, e.current, e.digest, len(e.begun))
	}
}

func TestLocalJoinFailureIsPrivate(t *testing.T) {
	e := &localEngine{engine: newEngine()}
	e.fails = errors.New("secret /path")
	var out, diagnostics bytes.Buffer
	in := io.NopCloser(strings.NewReader(said("1", "initialize", "") + "\n"))
	code := New(e.opener(t)).Run([]string{"--local", "claude"}, in, output{&out}, &diagnostics)
	if code != 1 || out.String() != unavailableLine("1") || diagnostics.Len() != 0 || e.current != 1 || e.loaded != 1 {
		t.Fatal(code, out.String(), diagnostics.String(), e.current, e.loaded)
	}
}

func TestLocalSignalBeforeInitialize(t *testing.T) {
	in, stdin := io.Pipe()
	defer stdin.Close()
	stop := make(chan struct{})
	var out, diagnostics bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- unavailable(stop, in, &out, &diagnostics)
	}()
	if _, err := io.WriteString(stdin, said("1", "initialize", "")); err != nil {
		t.Fatal(err)
	}
	close(stop)
	select {
	case code := <-done:
		if code != 1 || out.Len() != 0 || diagnostics.Len() != 0 {
			t.Fatal(code, out.String(), diagnostics.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting on stdin after the signal")
	}
}

func TestLocalSignalDuringInitialize(t *testing.T) {
	var out, diagnostics bytes.Buffer
	writer, entered, release := held(&out)
	stop := make(chan struct{})
	done := make(chan int, 1)
	line := said("1", "initialize", "") + "\n"
	in := io.NopCloser(strings.NewReader(line + line))
	go func() {
		done <- unavailable(stop, in, writer, &diagnostics)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no reply to initialize")
	}
	close(stop)
	close(release)
	if code := <-done; code != 1 || out.String() != unavailableLine("1") || diagnostics.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
}
