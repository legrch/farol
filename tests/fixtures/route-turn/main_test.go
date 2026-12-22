package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/boot/container"
	wire "github.com/legrch/farol/gen/desktop/v1"
	routedesktop "github.com/legrch/farol/modules/chat/desktop/route"
	chatclock "github.com/legrch/farol/modules/chat/infra/clock"
	owner "github.com/legrch/farol/modules/task/app/services/registry"
	desktopadapter "github.com/legrch/farol/modules/task/desktop/registry"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/lease"
	repository "github.com/legrch/farol/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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

// The close boot composes: the turn service writes the end of a turn that is in
// flight, here a Cancel whose Stop is out, before the live tasks are given up.
// The file is read as the close left it; the next open would call a task left
// running unknown too.
func TestTheTurnsCloseBeforeTheLiveTasksAreGivenUp(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory = filepath.Join(directory, "state")
	files, err := repository.New(filepath.Join(directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	admission, err := lease.NewAdmission(directory, fixtureBuild)
	if err != nil {
		t.Fatal(err)
	}
	tasks := owner.New(owner.Dependencies{Repository: files, Lease: admission, Clock: clock.System{}, IDs: id.Random{},
		Log: log.New(io.Discard, "", 0), Gate: &sync.Mutex{}})
	turns, queue, err := container.Turns(func(compose func(string) error) error { return compose(directory) }, tasks, chatclock.System{})
	if err != nil {
		t.Fatal(err)
	}
	methods, err := desktop.Merge(desktopadapter.Methods(tasks), routedesktop.Methods(turns, queue))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, body string) string {
		request := desktop.Request{Body: json.RawMessage(body)}
		if wire.RequiresOperationID(method) {
			request.OperationID = "operation"
		}
		outcome, err := methods[method].Handle(context.Background(), request)
		if err != nil || outcome.Status != "ok" {
			t.Error(method, outcome, err)
			return ""
		}
		return string(outcome.Data)
	}
	call("task.registry.open", `{}`)
	call("chat.route.receive", turn)
	call("chat.route.admit", `{"turn":"1","intent":"`+strings.Repeat("b", 64)+`"}`)
	call("chat.route.begin", `{"turn":"1"}`)
	call("chat.route.start", `{"turn":"1"}`)
	call("chat.route.grant", `{"turn":"1","epoch":"1"}`)
	cancelled := make(chan string, 1)
	go func() { cancelled <- call("chat.route.cancel", `{"thread":"t","epoch":"1"}`) }()
	if got := call("chat.route.next", `{}`); !strings.Contains(got, `"stop"`) {
		t.Fatal(got)
	}
	if err := container.CloseTasks(turns, tasks)(); err != nil {
		t.Fatal(err)
	}
	if got := <-cancelled; got != `{"stop":"outcome_unknown"}` {
		t.Fatal(got)
	}
	var stored strings.Builder
	entries, err := os.ReadDir(filepath.Join(directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(directory, "live-tasks", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		stored.Write(raw)
	}
	if !strings.Contains(stored.String(), `"outcome_unknown"`) {
		t.Fatal(stored.String())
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
