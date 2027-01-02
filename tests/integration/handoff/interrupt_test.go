//go:build darwin || linux

package handoff_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// What a real Codex does with a turn/interrupt that names another turn than the
// running one: the proof that codex.Interrupts stands on. The model is a local
// stand-in, so no account and no quota is used, and the program has a home of
// its own. It runs only where FAROL_TEST_CODEX names the executable.
func TestARealCodexInterruptsOnlyTheTurnThatIsNamed(t *testing.T) {
	codex := os.Getenv("FAROL_TEST_CODEX")
	if info, err := os.Stat(codex); codex == "" || err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		t.Skip("NOT RUN: FAROL_TEST_CODEX names no Codex")
	}
	real := startRealCodex(t, codex)
	real.call("initialize", map[string]any{"clientInfo": map[string]any{"name": "probe", "version": "1"}}).ok(t)
	real.send(map[string]any{"method": "initialized"})
	var started struct {
		Thread struct {
			ID string
		}
	}
	real.call("thread/start", map[string]any{
		"cwd":            real.work,
		"approvalPolicy": "never",
		"sandbox":        "read-only",
	}).into(t, &started)
	thread := started.Thread.ID
	turn := func() string {
		var made struct {
			Turn struct {
				ID string
			}
		}
		real.call("turn/start", map[string]any{
			"threadId": thread,
			"input": []any{map[string]any{
				"type": "text",
				"text": "hello",
			}},
		}).into(t, &made)
		return made.Turn.ID
	}
	ended := turn()
	if status, seen := real.turn("turn/completed", ended, 20*time.Second); !seen || status != "completed" {
		t.Fatal("the first turn", status, seen)
	}
	running := turn()
	if _, seen := real.turn("turn/started", running, 20*time.Second); !seen {
		t.Fatal("no second turn")
	}
	time.Sleep(time.Second)
	for name, named := range map[string]string{
		"the ended turn":   ended,
		"an invented turn": "019b0000-0000-7000-8000-000000000000",
	} {
		answer := real.call("turn/interrupt", map[string]any{
			"threadId": thread,
			"turnId":   named,
		})
		want := fmt.Sprintf("expected active turn id %s but found %s", named, running)
		if answer.Error == nil || answer.Error.Code != -32600 || answer.Error.Message != want {
			t.Fatalf("interrupt of %s: %+v %s", name, answer.Error, answer.Result)
		}
		t.Log("interrupt of", name, "->", answer.Error.Code, answer.Error.Message)
		if status, seen := real.turn("turn/completed", running, 2*time.Second); seen {
			t.Fatal(name, "ended the running turn", status)
		}
	}
	real.call("turn/interrupt", map[string]any{
		"threadId": thread,
		"turnId":   running,
	}).ok(t)
	status, seen := real.turn("turn/completed", running, 10*time.Second)
	if !seen || status != "interrupted" {
		t.Fatal("interrupt of the running turn", status, seen)
	}
	t.Log("interrupt of the running turn ->", status)
}

type realAnswer struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Params struct {
		Turn struct {
			ID     string
			Status string
		} `json:"turn"`
	} `json:"params"`
}

func (a realAnswer) ok(t *testing.T) {
	t.Helper()
	if a.Error != nil {
		t.Fatal(a.Error.Code, a.Error.Message)
	}
}

func (a realAnswer) into(t *testing.T, value any) {
	t.Helper()
	a.ok(t)
	if err := json.Unmarshal(a.Result, value); err != nil {
		t.Fatal(err)
	}
}

// realCodex is one app server over its standard streams.
type realCodex struct {
	t     *testing.T
	work  string
	input io.WriteCloser
	lines chan realAnswer
	notes []realAnswer
	asked int
}

func startRealCodex(t *testing.T, executable string) *realCodex {
	t.Helper()
	root := t.TempDir()
	home, work := filepath.Join(root, "h"), filepath.Join(root, "w")
	for _, folder := range []string{home, work} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	model := standInModel(t)
	config := fmt.Sprintf(`model = "stand-in"
model_provider = "local"
check_for_update_on_startup = false
[analytics]
enabled = false
[model_providers.local]
name = "local"
base_url = "%s/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
`, model)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "app-server")
	command.Dir = work
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "CODEX_HOME=" + home, "TMPDIR=" + root}
	var said bytes.Buffer
	command.Stderr = &said
	command.WaitDelay = 5 * time.Second
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	c := &realCodex{
		t:     t,
		work:  work,
		input: input,
		lines: make(chan realAnswer, 1024),
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		for decoder := json.NewDecoder(output); ; {
			var line realAnswer
			if decoder.Decode(&line) != nil {
				close(c.lines)
				return
			}
			c.lines <- line
		}
	}()
	t.Cleanup(func() {
		_ = input.Close()
		kill := time.AfterFunc(5*time.Second, func() { _ = command.Process.Kill() })
		defer kill.Stop()
		for drained := false; !drained; {
			select {
			case <-c.lines:
			case <-read:
				drained = true
			}
		}
		_ = command.Wait()
		if t.Failed() {
			t.Log(said.String())
		}
	})
	return c
}

func (c *realCodex) send(message any) {
	c.t.Helper()
	line, err := json.Marshal(message)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.input.Write(append(line, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

// next is the next line within the time. A notification is kept.
func (c *realCodex) next(end <-chan time.Time) (realAnswer, bool) {
	c.t.Helper()
	select {
	case line, open := <-c.lines:
		if !open {
			c.t.Fatal("Codex ended")
		}
		if line.Method != "" {
			c.notes = append(c.notes, line)
		}
		return line, true
	case <-end:
		return realAnswer{}, false
	}
}

func (c *realCodex) call(method string, params any) realAnswer {
	c.t.Helper()
	c.asked++
	c.send(map[string]any{
		"id":     c.asked,
		"method": method,
		"params": params,
	})
	for end := time.After(20 * time.Second); ; {
		line, read := c.next(end)
		if !read {
			c.t.Fatal("no answer to", method)
		}
		if line.Method == "" && line.ID == c.asked {
			return line
		}
	}
}

// turn waits for the notification of that name about the turn.
func (c *realCodex) turn(method, id string, within time.Duration) (string, bool) {
	c.t.Helper()
	for end := time.After(within); ; {
		for _, note := range c.notes {
			if note.Method == method && note.Params.Turn.ID == id {
				return note.Params.Turn.Status, true
			}
		}
		if _, read := c.next(end); !read {
			return "", false
		}
	}
}

// standInModel answers the first turn and then keeps every later one running.
func standInModel(t *testing.T) string {
	var asked atomic.Int32
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		n := asked.Add(1)
		w.Header().Set("content-type", "text/event-stream")
		event := func(kind string, data map[string]any) {
			data["type"] = kind
			line, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, line)
			w.(http.Flusher).Flush()
		}
		event("response.created", map[string]any{"response": map[string]any{"id": fmt.Sprint("r", n)}})
		if n > 1 {
			select {
			case <-released:
			case <-r.Context().Done():
			}
			return
		}
		event("response.output_item.done", map[string]any{
			"output_index": 0,
			"item": map[string]any{
				"type":    "message",
				"role":    "assistant",
				"id":      "m1",
				"content": []any{map[string]any{"type": "output_text", "text": "done"}},
			},
		})
		event("response.completed", map[string]any{"response": map[string]any{
			"id": "r1",
			"usage": map[string]any{
				"input_tokens":          1,
				"input_tokens_details":  nil,
				"output_tokens":         1,
				"output_tokens_details": nil,
				"total_tokens":          2,
			},
		}})
	}))
	t.Cleanup(func() { close(released); server.Close() })
	return server.URL
}
