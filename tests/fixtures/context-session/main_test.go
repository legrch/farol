package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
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
	go func() {
		code := run(args, input, output, io.Discard)
		// A fixture that ends early fails the call that waits for it.
		input.Close()
		output.Close()
		done <- code
	}()
	sequence := 0
	context := &wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "context-session-generation",
	}
	call := func(method, body string) wire.Outcome {
		t.Helper()
		sequence++
		params := wire.Call{
			Body:    json.RawMessage(body),
			Context: context,
		}
		if method == "core.handshake" {
			params.Context = nil
		}
		if wire.RequiresOperationID(method) {
			operation := "operation"
			params.OperationId = &operation
		}
		request, err := json.Marshal(wire.Request{
			Jsonrpc: "2.0",
			Id:      "desktop-call:d0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence),
			Method:  method,
			Params:  params,
		})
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
	hello, _ := json.Marshal(wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		BuildId:       fixtureBuild,
		ProfileId:     "profile",
	})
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

// recovered asks for the recovery, after the registry, and answers the state.
func recovered(t *testing.T, call func(method, body string) wire.Outcome) wire.TaskRegistryState {
	t.Helper()
	if got := call("task.registry.open", `{}`); got.Status != "ok" {
		t.Fatal(got)
	}
	got := call("task.context.recover", `{}`)
	var state wire.TaskRegistryState
	if got.Status != "ok" || json.Unmarshal(got.Data, &state) != nil {
		t.Fatal(got)
	}
	return state
}

// The composed owners follow their own fence over the store and keep what the
// start concluded in the state directory.
func TestFixtureLaysWhatAnEarlierVersionLeft(t *testing.T) {
	for _, left := range []string{"settled", "sent"} {
		t.Run(left, func(t *testing.T) {
			directory, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// The registry takes only a private directory.
			if err := os.Chmod(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CONTEXT_SESSION_LEFT", left)
			call, end := served(t, "serve", "--state-directory", directory)
			state := recovered(t, call)
			if len(state.Tasks) != 1 || state.Tasks[0].TaskId != LeftTask {
				t.Fatalf("%+v", state)
			}
			// No record stands, so the store is left alone until the task goes.
			task := `{"taskId":"` + LeftTask + `"}`
			if got := call("task.context.delete", task); got.Status != "refused" {
				t.Fatal(got)
			}
			if got := call("task.registry.close", `{"taskId":"`+LeftTask+`","turnId":"turn-left"}`); got.Status != "ok" {
				t.Fatal(got)
			}
			// A summary that may still run keeps what its task stored.
			want := `{"status":"deleted"}`
			if left == "sent" {
				want = `{"status":"failed"}`
			}
			if got := call("task.context.delete", task); got.Status != "ok" || string(got.Data) != want {
				t.Fatal(got, string(got.Data))
			}
			if code := end(); code != 0 {
				t.Fatalf("exit %d", code)
			}
		})
	}
}

func TestFixtureRefusesALaunchWithoutAStateDirectory(t *testing.T) {
	input, _ := io.Pipe()
	_, output := io.Pipe()
	for _, args := range [][]string{{"serve"}, {"--state-directory"}, {"--state-directory", "relative"}} {
		if code := run(args, input, output, io.Discard); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}
