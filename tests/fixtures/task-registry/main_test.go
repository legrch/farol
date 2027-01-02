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
func served(t *testing.T, set faultSettings, args ...string) (func(method, body string) wire.Outcome, func() int) {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- run(args, set, input, output, io.Discard) }()
	sequence := 0
	context := &wire.Context{ProfileId: "profile"}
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
	got := call("core.handshake", string(hello))
	if got.Status != "ok" {
		t.Fatal(got)
	}
	context.BackendGeneration = got.Context.BackendGeneration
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

func TestFixtureServesTheLiveTasks(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The registry makes its state directory private itself.
	call, end := served(t, faultSettings{}, "serve", "--profile", "profile", "--state-directory", filepath.Join(directory, "state"))
	for _, method := range []string{"task.registry.open", "task.registry.admit"} {
		if got := call(method, `{}`); got.Status != "ok" {
			t.Fatal(method, got)
		}
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

const (
	change = `{"kind":"general","now":"2026-12-24T00:00:00.000Z","input":"{\"openAtLaunch\":\"home\",\"sidebarDefault\":\"rail\",\"activityDetail\":\"summary\"}"}`
	event  = `{"writer":"0000000000001-00000000-0000-4000-8000-000000000001","entries":[{"workspaceId":"workspace",` +
		`"event":{"source":"Setup","kind":"hub.start","target":{},"at":1,"durationMs":0,"stated":{"outcome":"done","code":null}}}]}`
)

// The settings and the log are saved in the state directory, and the record is
// whole frames in the order they were read.
func TestFixtureServesTheSettingsAndTheLogAndRecordsWhatItReads(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"serve", "--profile", "profile", "--state-directory", filepath.Join(directory, "state")}
	set := faultSettings{received: filepath.Join(directory, "received")}
	call, end := served(t, set, args...)
	if got := call("computer.settings.document.change", change); got.Status != "ok" || !strings.Contains(string(got.Data), `"status":"done"`) {
		t.Fatal(got.Status, string(got.Data))
	}
	if got := call("operation.log.append", event); got.Status != "ok" || !strings.Contains(string(got.Data), `"saved":true`) {
		t.Fatal(got.Status, string(got.Data))
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	saved, err := os.ReadFile(filepath.Join(directory, "state", "config.json"))
	if err != nil || !strings.Contains(string(saved), `"rail"`) {
		t.Fatal(string(saved), err)
	}
	record, err := os.Open(set.received)
	if err != nil {
		t.Fatal(err)
	}
	defer record.Close()
	for _, method := range []string{"core.handshake", "computer.settings.document.change", "operation.log.append"} {
		frame, err := ipc.ReadFrame(record)
		var request wire.Request
		if err != nil || json.Unmarshal(frame, &request) != nil || request.Method != method {
			t.Fatal(method, string(frame), err)
		}
	}
	if _, err := ipc.ReadFrame(record); err != io.EOF {
		t.Fatal(err)
	}
	// No launch writes over the record of another.
	var said strings.Builder
	if code := run(args, set, nil, nil, &said); code != 2 || said.String() != "fixture_record_failed\n" {
		t.Fatal(code, said.String())
	}
}

func TestAHeldRequestIsReadAndWaits(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := faultSettings{
		faults:   t.TempDir(),
		received: filepath.Join(directory, "received"),
	}
	hold := filepath.Join(set.faults, "operation.log.append")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	call, end := served(t, set, "serve", "--profile", "profile", "--state-directory", filepath.Join(directory, "state"))
	answered := make(chan string, 1)
	go func() { answered <- call("operation.log.append", event).Status }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if raw, _ := os.ReadFile(set.received); strings.Contains(string(raw), `"hub.start"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the held request was not read")
		}
	}
	select {
	case status := <-answered:
		t.Fatal("the held request was answered", status)
	case <-time.After(50 * time.Millisecond):
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	if status := <-answered; status != "ok" {
		t.Fatal(status)
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestFixtureWithoutAStateDirectoryRefusesTheLiveTasks(t *testing.T) {
	call, end := served(t, faultSettings{}, "serve", "--profile", "profile")
	got := call("task.registry.open", `{}`)
	if got.Status != "unavailable" || got.Code == nil || *got.Code != "TASK_STATE_UNAVAILABLE" {
		t.Fatal(got)
	}
	if code := end(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestFixtureRefusesARelativeStateDirectory(t *testing.T) {
	input, _ := io.Pipe()
	_, output := io.Pipe()
	if code := run([]string{"--state-directory", "relative"}, faultSettings{}, input, output, io.Discard); code != 2 {
		t.Fatal(code)
	}
}
