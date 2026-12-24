package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	routedesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/route"
	chatclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	desktopadapter "github.com/legrch/farol/apps/engine/modules/task/desktop/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	repository "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// served runs the fixture and answers one request after another.
func served(t *testing.T, set settings, args ...string) (func(method, body string) wire.Outcome, func() int) {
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

const turn = `{"thread":"t","key":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
	`"binding":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mentions":[]}`

func TestFixtureServesATurnAndItsTask(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The registry makes its state directory private itself.
	call, end := served(t, settings{}, "serve", "--profile", "profile", "--state-directory", filepath.Join(directory, "state"))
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
	set := settings{received: filepath.Join(directory, "received")}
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
	set := settings{faults: t.TempDir(), received: filepath.Join(directory, "received")}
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

// direct is what boot composes, without the server: the live tasks with the
// fixture's faults and the turns over them.
type direct struct {
	t         *testing.T
	directory string
	faults    string
	tasks     *owner.Service
	turns     *routedesktop.Turns
	methods   map[string]desktop.Method
}

func composed(t *testing.T) *direct {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &direct{t: t, directory: filepath.Join(directory, "state"), faults: t.TempDir()}
	files, err := repository.New(filepath.Join(d.directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	admission, err := lease.NewAdmission(d.directory, fixtureBuild)
	if err != nil {
		t.Fatal(err)
	}
	d.tasks = owner.New(owner.Dependencies{Repository: faults{files, d.faults}, Lease: admission, Clock: clock.System{},
		IDs: id.Random{}, Log: log.New(io.Discard, "", 0), Gate: &sync.Mutex{}})
	d.turns, err = container.Turns(func(compose func(string) error) error { return compose(d.directory) }, d.tasks, chatclock.System{})
	if err != nil {
		t.Fatal(err)
	}
	d.methods, err = desktop.Merge(desktopadapter.Methods(d.tasks), d.turns.Methods())
	if err != nil {
		t.Fatal(err)
	}
	d.call("task.registry.open", `{}`)
	return d
}

// call sends one request and answers its data when ok, else status and code.
func (d *direct) call(method, body string) string {
	request := desktop.Request{Body: json.RawMessage(body)}
	if wire.RequiresOperationID(method) {
		request.OperationID = "operation"
	}
	outcome, err := d.methods[method].Handle(context.Background(), request)
	if err != nil {
		d.t.Error(method, err)
		return ""
	}
	if outcome.Status == "ok" {
		return string(outcome.Data)
	}
	return outcome.Status + " " + outcome.Code
}

const admit = `{"turn":"1","intent":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`

// stored is the live tasks' files as they are.
func (d *direct) stored() string {
	d.t.Helper()
	var all strings.Builder
	entries, err := os.ReadDir(filepath.Join(d.directory, "live-tasks"))
	if err != nil {
		d.t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(d.directory, "live-tasks", entry.Name()))
		if err != nil {
			d.t.Fatal(err)
		}
		all.Write(raw)
	}
	return all.String()
}

// The close boot composes: the turn service writes the end of a turn that is in
// flight, here a Cancel whose Stop is out, before the live tasks are given up.
// The file is read as the close left it; the next open would call a task left
// running unknown too.
func TestTheTurnsCloseBeforeTheLiveTasksAreGivenUp(t *testing.T) {
	d := composed(t)
	d.call("chat.route.receive", turn)
	d.call("chat.route.admit", admit)
	d.call("chat.route.begin", `{"turn":"1"}`)
	d.call("chat.route.start", `{"turn":"1"}`)
	d.call("chat.route.grant", `{"turn":"1","epoch":"1"}`)
	cancelled := make(chan string, 1)
	go func() { cancelled <- d.call("chat.route.cancel", `{"thread":"t","epoch":"1"}`) }()
	if got := d.call("chat.route.next", `{}`); !strings.Contains(got, `"stop"`) {
		t.Fatal(got)
	}
	if err := container.CloseTasks(d.turns, d.tasks)(); err != nil {
		t.Fatal(err)
	}
	if got := <-cancelled; got != `{"stop":"outcome_unknown"}` {
		t.Fatal(got)
	}
	if stored := d.stored(); !strings.Contains(stored, `"outcome_unknown"`) {
		t.Fatal(stored)
	}
}

// A registry write that outlasts the call's bound may still be made, so the
// turns are not closed, at retirement or at release, until it has ended.
func TestAWriteBlockedPastItsBoundKeepsTheTurnsOpen(t *testing.T) {
	d := composed(t)
	d.call("chat.route.receive", turn)
	d.call("chat.route.admit", admit)
	held := filepath.Join(d.faults, "hold")
	if err := os.WriteFile(held, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(held)
	if got := d.call("chat.route.begin", `{"turn":"1"}`); got != "unknown FAROL_TURN_STATE_UNKNOWN" {
		t.Fatal(got)
	}
	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := d.turns.Seal(short); !errors.Is(err, routedesktop.ErrOpen) {
		t.Fatal(err)
	}
	if strings.Contains(d.stored(), `"t"`) {
		t.Fatal("the held write was made")
	}
	if err := os.Remove(held); err != nil {
		t.Fatal(err)
	}
	if err := d.turns.Seal(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The late admission was left idle before the close was confirmed.
	if stored := d.stored(); !strings.Contains(stored, `"idle"`) || strings.Contains(stored, `"running"`) {
		t.Fatal(stored)
	}
	if err := container.CloseTasks(d.turns, d.tasks)(); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureWithoutAStateDirectoryRefusesEveryTurn(t *testing.T) {
	call, end := served(t, settings{}, "serve", "--profile", "profile")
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
	if code := run([]string{"--state-directory", "relative"}, settings{}, input, output, io.Discard); code != 2 {
		t.Fatal(code)
	}
}
