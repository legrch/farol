package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// served runs the fixture and answers one request after another.
func served(t *testing.T, args ...string) (func(method, body string) wire.Outcome, func() int) {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- run(args, input, output, io.Discard) }()
	sequence := 0
	context := &wire.Context{ProfileId: "profile", BackendGeneration: "context-session-generation"}
	call := func(method, body string) wire.Outcome {
		t.Helper()
		sequence++
		params := wire.Call{Body: json.RawMessage(body), Context: context}
		if method == "core.handshake" {
			params.Context = nil
		}
		if wire.RequiresOperationID(method) {
			operation := "operation"
			params.OperationId = &operation
		}
		request, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: "desktop-call:d0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence), Method: method, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		if err := ipc.WriteFrame(send, request); err != nil {
			t.Fatal(err)
		}
		frame, err := ipc.ReadFrame(receive)
		if err != nil {
			t.Fatal(err)
		}
		var response wire.Response
		if err := json.Unmarshal(frame, &response); err != nil || response.Result == nil {
			t.Fatal(method, string(frame), err)
		}
		return *response.Result
	}
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, BuildId: fixtureBuild, ProfileId: "profile"})
	if got := call("core.handshake", string(hello)); got.Status != "ok" {
		t.Fatal(got)
	}
	return call, func() int {
		t.Helper()
		if err := send.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case code := <-done:
			return code
		case <-time.After(5 * time.Second):
			t.Fatal("fixture did not end")
			return -1
		}
	}
}

const named = `{"owner":"owner","profile":"profile"}`

func TestFixtureServesTheContextOwner(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	call, end := served(t, "serve", "--profile", "profile", "--state-directory", directory)
	if got := call("chat.session.open", named); got.Status != "ok" {
		t.Fatal(got)
	}
	// The composed owner follows its own fence over the store and keeps what the
	// start concluded in the state directory: the desktop is asked nothing.
	if got := call("chat.session.restore", `{"tasks":[],"loaded":true,"model":"chatgpt"}`); got.Status != "ok" {
		t.Fatal(got)
	}
	record := filepath.Join(directory, "summary-fence-recovery.json")
	var next wire.ChatSessionNext
	if err := json.Unmarshal(call("chat.session.next", `{}`).Data, &next); err != nil {
		t.Fatal(err)
	}
	if next.Done == nil || next.Done.Restored == nil {
		t.Fatalf("%+v", next)
	}
	written, err := os.ReadFile(record)
	if err != nil || !strings.HasSuffix(string(written), `","status":"reconciled","unresolved":0}`+"\n") {
		t.Fatalf("%s %v", written, err)
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestFixtureLaysWhatAnEarlierVersionLeft(t *testing.T) {
	for left, unresolved := range map[string]string{"settled": "0", "sent": "1"} {
		t.Run(left, func(t *testing.T) {
			directory, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("CONTEXT_SESSION_LEFT", left)
			call, end := served(t, "serve", "--profile", "profile", "--state-directory", directory)
			if got := call("chat.session.open", `{"owner":"owner-desktop","profile":"profile-isolated-farol"}`); got.Status != "ok" {
				t.Fatal(got)
			}
			if got := call("chat.session.restore", `{"tasks":[{"task":"`+LeftTask+`"}],"loaded":true,"model":"chatgpt"}`); got.Status != "ok" {
				t.Fatal(got)
			}
			var next wire.ChatSessionNext
			if err := json.Unmarshal(call("chat.session.next", `{}`).Data, &next); err != nil {
				t.Fatal(err)
			}
			if next.Done == nil || next.Done.Restored == nil || len(next.Done.Restored.Views) != 1 {
				t.Fatalf("%+v", next)
			}
			if code := end(); code != 0 {
				t.Fatalf("exit %d", code)
			}
			written, err := os.ReadFile(filepath.Join(directory, "summary-fence-recovery.json"))
			if err != nil || !strings.Contains(string(written), `"unresolved":`+unresolved+`}`) {
				t.Fatalf("%s %v", written, err)
			}
		})
	}
}

func TestFixtureWithoutAStateDirectoryHasNoOwner(t *testing.T) {
	call, end := served(t, "serve", "--profile", "profile")
	if got := call("chat.session.open", named); got.Status != "unavailable" {
		t.Fatal(got)
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}
