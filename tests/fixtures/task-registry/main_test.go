package main

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

func TestFixtureServesTheRegistryOverItsStateDirectory(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"serve", "--profile", "profile", "--state-directory", directory}, input, output, io.Discard)
	}()
	sequence := 0
	call := func(method string, body any, context *wire.Context, operation *string) wire.Response {
		t.Helper()
		sequence++
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: "desktop-call:d0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence), Method: method, Params: wire.Call{Body: raw, Context: context, OperationId: operation}})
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
		if err := json.Unmarshal(frame, &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	call("core.handshake", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, BuildId: fixtureBuild, ProfileId: "profile"}, nil, nil)
	operation := "open-1"
	opened := call("task.registry.open", struct{}{}, &wire.Context{ProfileId: "profile", BackendGeneration: "task-registry-generation"}, &operation)
	if opened.Result == nil || opened.Result.Status != "ok" || !strings.Contains(string(opened.Result.Data), `"revision":"0"`) {
		t.Fatalf("open: %+v", opened)
	}
	if err := send.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fixture did not end")
	}
}

func TestFixtureRefusesALaunchWithoutAStateDirectory(t *testing.T) {
	input, _ := io.Pipe()
	_, output := io.Pipe()
	for _, args := range [][]string{{"serve", "--profile", "profile"}, {"--state-directory"}, {"--state-directory", "relative"}} {
		if code := run(args, input, output, io.Discard); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}
