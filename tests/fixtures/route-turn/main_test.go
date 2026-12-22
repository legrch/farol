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

// served runs the fixture and answers one request after another.
func served(t *testing.T, args ...string) (func(method, body string) wire.Outcome, func() int) {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- run(args, "", input, output, io.Discard) }()
	sequence := 0
	context := &wire.Context{ProfileId: "profile", BackendGeneration: "route-turn-generation"}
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

const turn = `{"thread":"t","key":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
	`"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mentions":[]}`

func TestFixtureServesATurnAndItsTask(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The registry makes its state directory private itself.
	call, end := served(t, "serve", "--profile", "profile", "--state-directory", filepath.Join(directory, "state"))
	for _, step := range [][2]string{
		{"task.registry.open", `{}`},
		{"chat.route.receive", turn},
		{"chat.route.admit", `{"turn":"1","intent":"` + strings.Repeat("b", 64) + `"}`},
		{"chat.route.begin", `{"turn":"1"}`},
		{"chat.route.start", `{"turn":"1"}`},
	} {
		if got := call(step[0], step[1]); got.Status != "ok" {
			t.Fatal(step[0], got)
		}
	}
	// A turn in flight does not hold the close back.
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestFixtureWithoutAStateDirectoryRefusesEveryTurn(t *testing.T) {
	call, end := served(t, "serve", "--profile", "profile")
	got := call("chat.route.receive", turn)
	if got.Status != "unavailable" || got.Code == nil || *got.Code != "route_turn_unavailable" {
		t.Fatal(got)
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestFixtureRefusesARelativeStateDirectory(t *testing.T) {
	input, _ := io.Pipe()
	_, output := io.Pipe()
	if code := run([]string{"--state-directory", "relative"}, "", input, output, io.Discard); code != 2 {
		t.Fatal(code)
	}
}
