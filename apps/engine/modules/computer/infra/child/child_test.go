//go:build darwin || linux

package child

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// played names, in the environment, what this test binary plays when it is
// started as an engine.
const played = "CHILD_TEST_ENGINE"

const build = "b0b0"

// document is the state of the settings that a connector's answer carries.
const document = `{"sequence":"1","served":"none"}`

func TestMain(m *testing.M) {
	if part := os.Getenv(played); part != "" && len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(play(part))
	}
	os.Exit(m.Run())
}

// play answers the requests of its standard input as an engine does.
func play(part string) int {
	switch part {
	case "locked":
		fmt.Fprint(os.Stderr, "farol backend: another Farol is running with this profile: ")
		fmt.Fprint(os.Stderr, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\n")
		return 1
	case "deaf":
		time.Sleep(time.Minute)
		return 0
	}
	group, _ := syscall.Getpgid(0)
	_, listed := os.LookupEnv("SSL_CERT_FILE")
	fmt.Fprintf(os.Stderr, "args %s\ngroup %t certificates %t\n", strings.Join(os.Args[1:], " "), group == os.Getpid(), listed)
	for {
		raw, err := ipc.ReadFrame(os.Stdin)
		if err != nil {
			return 0
		}
		var request wire.Request
		if wire.Validate("Request", raw) != nil || json.Unmarshal(raw, &request) != nil {
			return 3
		}
		fmt.Fprintln(os.Stderr, "asked", request.Method, string(request.Params.Body))
		response := wire.Response{Jsonrpc: "2.0", Id: &request.Id}
		outcome := &wire.Outcome{Status: "ok", RequestId: request.Id, Context: wire.Context{ProfileId: "p", BackendGeneration: "g"}, OperationId: request.Params.OperationId}
		switch request.Method {
		case "core.handshake":
			outcome.Data, _ = json.Marshal(wire.Identity{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: build, ProfileId: "p", BackendGeneration: "g", Capabilities: []string{"core.status"}, MaxFrameBytes: ipc.MaxFrameBytes})
		case "core.fresh.close":
			outcome.Data = json.RawMessage(`{"drained":` + map[bool]string{true: "false", false: "true"}[part == "held"] + `}`)
		case "computer.desktop.facts":
			outcome.Data = json.RawMessage(`{"applied":` + map[bool]string{true: "false", false: "true"}[part == "stale"] + `}`)
		case "computer.folder.withdraw":
			answer := map[string]any{"status": "done", "state": json.RawMessage(document), "settled": true, "drifts": []string{}, "vanished": 0, "withdrawn": true, "unmeasured": []string{}}
			if part == "unsettled" {
				answer["status"], answer["code"], answer["settled"] = "refused", "SOME_CODE", false
			}
			outcome.Data, _ = json.Marshal(answer)
		case "computer.connector.start", "computer.connector.stop":
			answer := map[string]any{"status": "done", "state": json.RawMessage(document)}
			if status, code, given := strings.Cut(part, " with "); given {
				answer["status"], answer["code"] = status, code
			}
			outcome.Data, _ = json.Marshal(answer)
		default:
			outcome.Data = json.RawMessage(`{"saved":true,"drained":true}`)
		}
		if crossed, method, _ := strings.Cut(part, " at "); method == request.Method {
			other := "other"
			switch crossed {
			case "request":
				outcome.RequestId = other
			case "operation":
				outcome.OperationId = &other
			case "profile":
				outcome.Context.ProfileId = other
			case "generation":
				outcome.Context.BackendGeneration = other
			}
		}
		if part == "deafened" && request.Method != "core.handshake" {
			time.Sleep(time.Minute)
		}
		if part == "refusing" {
			response.Error = &wire.Fault{Code: -32001, Message: "PROFILE_BINDING_INVALID"}
		} else {
			response.Result = outcome
		}
		encoded, _ := json.Marshal(response)
		if part == "late" && request.Method == "operation.log.flush" {
			time.Sleep(300 * time.Millisecond)
		}
		if ipc.WriteFrame(os.Stdout, encoded) != nil {
			return 4
		}
		if part == "refusing" {
			return 1
		}
	}
}

func start(t *testing.T, part string) (client.Engine, *bytes.Buffer) {
	t.Helper()
	t.Setenv(played, part)
	t.Setenv("SSL_CERT_FILE", "/elsewhere")
	said := &bytes.Buffer{}
	engine, err := Entry{BuildID: build, Executable: os.Args[0]}.Start(client.EngineLaunch{StateDirectory: "/state", Home: "/home", Diagnostics: said})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		engine.CloseInput()
		engine.Kill()
		<-engine.Exited()
	})
	return engine, said
}

func within(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func exit(t *testing.T, engine client.Engine) client.EngineExit {
	t.Helper()
	select {
	case <-engine.Exited():
		return engine.Exit()
	case <-time.After(20 * time.Second):
		t.Fatal("the engine did not leave")
		return client.EngineExit{}
	}
}

func TestTheEngineIsStartedAndAskedAsTheDesktopDoes(t *testing.T) {
	engine, said := start(t, "serving")
	ctx := within(t)
	identity, err := engine.Greet(ctx)
	if err != nil || identity != (client.EngineIdentity{ProfileID: "p", BuildID: build}) {
		t.Fatal(identity, err)
	}
	if err := engine.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := engine.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	engine.CloseInput()
	if left := exit(t, engine); left != (client.EngineExit{}) {
		t.Fatal(left, said)
	}
	lines := strings.Split(strings.TrimSuffix(said.String(), "\n"), "\n")
	args := strings.Fields(lines[0])[1:]
	for index, prefix := range []string{"serve", "--startup-mode=fresh", "--host-lifetime=", "--child-launch=", "--state-directory=/state", "--owner=owner-desktop", "--home=/home"} {
		if !strings.HasPrefix(args[index], prefix) {
			t.Fatal(args)
		}
	}
	if len(args) != 7 || args[2][len("--host-lifetime="):] == args[3][len("--child-launch="):] {
		t.Fatal(args)
	}
	if lines[1] != "group true certificates false" {
		t.Fatal(lines[1])
	}
	asked := []string{}
	for _, line := range lines[2:] {
		asked = append(asked, strings.Fields(line)[1])
	}
	if !slices.Equal(asked, []string{"core.handshake", "operation.log.flush", "core.fresh.close"}) ||
		!strings.Contains(lines[2], `"profileId":"unstated"`) || !strings.Contains(lines[3], `"closing":true`) {
		t.Fatal(lines)
	}
}

// A request that was given up does not leave its answer to the next one.
func TestALateAnswerIsPassedOver(t *testing.T) {
	engine, _ := start(t, "late")
	ctx := within(t)
	if _, err := engine.Greet(ctx); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := engine.Flush(short); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	if err := engine.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

// An outcome of another request, operation, profile or backend confirms nothing,
// though it comes under the ID that was asked.
func TestACrossedAnswerIsNotTaken(t *testing.T) {
	invalid := func(err error) bool {
		said, ok := err.(*failure.Error)
		return ok && said.Code() == codeAnswer
	}
	for _, crossed := range []string{"request", "operation", "profile", "generation"} {
		engine, _ := start(t, crossed+" at core.handshake")
		if _, err := engine.Greet(within(t)); !invalid(err) {
			t.Error(crossed, "handshake:", err)
		}
		engine, _ = start(t, crossed+" at core.fresh.close")
		if _, err := engine.Greet(within(t)); err != nil {
			t.Fatal(err)
		}
		if err := engine.Drain(within(t)); !invalid(err) {
			t.Error(crossed, "close:", err)
		}
	}
}

// connected is an engine that was asked to run its connector up to its start.
func connected(t *testing.T, part string, facts client.HostFacts) (client.Engine, *bytes.Buffer) {
	t.Helper()
	engine, said := start(t, part)
	ctx := within(t)
	if _, err := engine.Greet(ctx); err != nil {
		t.Fatal(err)
	}
	if err := engine.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tell(ctx, facts); err != nil {
		t.Fatal(err)
	}
	return engine, said
}

func TestAConnectorIsAskedForAsTheDesktopDoes(t *testing.T) {
	facts := client.HostFacts{Home: "/home", Tunnel: &client.TunnelExecutable{Path: "/client", SHA256: strings.Repeat("a", 64)}}
	engine, said := connected(t, "serving", facts)
	ctx := within(t)
	if err := engine.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	facts.Tunnel, facts.Quitting = nil, true
	if err := engine.Tell(ctx, facts); err != nil {
		t.Fatal(err)
	}
	if err := engine.Disconnect(ctx, time.UnixMilli(1_700_000_000_123)); err != nil {
		t.Fatal(err)
	}
	engine.CloseInput()
	exit(t, engine)
	asked := strings.Split(strings.TrimSuffix(said.String(), "\n"), "\n")[3:]
	directory, _ := json.Marshal(filepath.Dir(os.Args[0]))
	executable, _ := json.Marshal(os.Args[0])
	temp, _ := json.Marshal(filepath.Clean(os.TempDir()))
	paths := fmt.Sprintf(`"resources":{"executable":%s,"directory":%s,"pinned":false,"home":"/home","temp":%s`, executable, directory, temp)
	client := `,"client":{"path":"/client","sha256":"` + strings.Repeat("a", 64) + `"}}`
	want := []struct{ method, body string }{
		{"task.registry.open", `{}`},
		{"task.context.recover", `{}`},
		{"computer.settings.document.publish", `{}`},
		{"computer.custody.settle", `{}`},
		{"computer.desktop.facts", `{"counter":"1","quit":false,"update":false,"agent":false,"configuring":false,"fresh":true,` + paths + client + `}`},
		{"computer.folder.withdraw", `{}`},
		{"computer.connector.start", `{"kind":"start"}`},
		{"computer.desktop.facts", `{"counter":"2","quit":true,"update":false,"agent":false,"configuring":false,"fresh":true,` + paths + `}}`},
		{"computer.connector.stop", `{"kind":"quit","deadlineMillis":"1700000000123"}`},
	}
	if len(asked) != len(want) {
		t.Fatal(asked)
	}
	for index, one := range want {
		method, body, _ := strings.Cut(strings.TrimPrefix(asked[index], "asked "), " ")
		if method != one.method || !sameJSON(t, body, one.body) {
			t.Errorf("%s\n%s\n%s", method, body, one.body)
		}
	}
}

func sameJSON(t *testing.T, one, other string) bool {
	t.Helper()
	var values [2]any
	for index, text := range []string{one, other} {
		if err := json.Unmarshal([]byte(text), &values[index]); err != nil {
			t.Fatal(text, err)
		}
	}
	return reflect.DeepEqual(values[0], values[1])
}

// A folder that is gone and keeps its check holds the start back, as at the
// desktop's launch.
func TestNothingStartsOverAFolderThatKeepsItsCheck(t *testing.T) {
	engine, said := connected(t, "unsettled", client.HostFacts{Home: "/home"})
	var refusal *failure.Error
	if err := engine.Connect(within(t)); !errors.As(err, &refusal) || refusal.Code() != "SOME_CODE" {
		t.Fatal(err)
	}
	engine.CloseInput()
	exit(t, engine)
	if strings.Contains(said.String(), "computer.connector.start") {
		t.Fatal(said)
	}
}

// A signal between two steps is not followed by the next one.
func TestNothingIsAskedAfterTheEndOfItsTime(t *testing.T) {
	engine, said := connected(t, "serving", client.HostFacts{Home: "/home"})
	over, cancel := context.WithCancel(context.Background())
	cancel()
	if err := engine.Connect(over); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	engine.CloseInput()
	exit(t, engine)
	if strings.Contains(said.String(), "computer.folder.withdraw") {
		t.Fatal(said)
	}
}

// An engine that reads nothing holds back neither the request nor the next one.
func TestAnEngineThatDoesNotReadIsGivenUpInTime(t *testing.T) {
	engine, _ := start(t, "deafened")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	for _, request := range []func(context.Context) error{engine.Flush, func(ctx context.Context) error {
		// More than the pipe holds.
		return engine.Tell(ctx, client.HostFacts{Home: "/" + strings.Repeat("h", ipc.MaxFrameBytes/2)})
	}} {
		limit, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if err := request(limit); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		cancel()
	}
	if err := engine.Disconnect(within(t), time.Now()); !errors.Is(err, client.ErrEngineSilent) {
		t.Fatal(err)
	}
	engine.CloseInput()
	engine.Kill()
	exit(t, engine)
}

// Facts that the engine passed over leave its admission as it was.
func TestFactsThatAreNotTakenFail(t *testing.T) {
	engine, _ := start(t, "stale")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tell(within(t), client.HostFacts{Home: "/home"}); err == nil || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestAConnectorThatDoesNotRunOrStopGivesTheCode(t *testing.T) {
	for status, kind := range map[string]failure.Kind{"refused": failure.Refused, "unknown": failure.Unknown} {
		engine, _ := connected(t, status+" with SOME_CODE", client.HostFacts{Home: "/home"})
		for name, err := range map[string]error{"start": engine.Connect(within(t)), "stop": engine.Disconnect(within(t), time.Now())} {
			said, ok := err.(*failure.Error)
			if !ok || said.Code() != "SOME_CODE" || failure.Of(err) != kind {
				t.Error(status, name, err)
			}
		}
	}
}

func TestAnUndrainedCloseFails(t *testing.T) {
	engine, _ := start(t, "held")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	if engine.Drain(within(t)) == nil {
		t.Fatal("an engine that is not drained was taken as closed")
	}
}

func TestARefusedHandshakeGivesTheCode(t *testing.T) {
	engine, _ := start(t, "refusing")
	_, err := engine.Greet(within(t))
	if said, ok := err.(*failure.Error); !ok || said.Code() != "PROFILE_BINDING_INVALID" {
		t.Fatal(err)
	}
	if left := exit(t, engine); left.Code != 1 || left.Signalled {
		t.Fatal(left)
	}
}

func TestAnEngineThatLeavesWithoutAnswering(t *testing.T) {
	engine, said := start(t, "locked")
	if _, err := engine.Greet(within(t)); err == nil {
		t.Fatal("greeted")
	}
	if left := exit(t, engine); left != (client.EngineExit{Code: 1, Refusal: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}) {
		t.Fatal(left)
	}
	// Its standard error still arrived as it was written.
	if !strings.Contains(said.String(), "another Farol is running with this profile") {
		t.Fatal(said)
	}
}

func TestAKilledEngineLeftBySignal(t *testing.T) {
	engine, _ := start(t, "deaf")
	engine.CloseInput()
	engine.Kill()
	if left := exit(t, engine); !left.Signalled || left.Code != -1 {
		t.Fatal(left)
	}
}

// Only the last word of serve's own line is taken for a code.
func TestTheRefusalOfADiagnosticLine(t *testing.T) {
	for line, want := range map[string]string{
		"farol backend: native_profile_storage_invalid":  "native_profile_storage_invalid",
		"farol backend: PROFILE_PATH_REFUSED":            "PROFILE_PATH_REFUSED",
		"farol backend: open /private/a_b: no such file": "",
		"farol backend: open /private/a_b":               "",
		"other: PROFILE_PATH_REFUSED":                    "",
		"farol backend: " + strings.Repeat("x_", 2000):   "",
		"farol-reading 3":                                "",
		"farol backend: words: SOME_CODE (authority-st)": "SOME_CODE",
	} {
		said := &diagnostics{}
		_, _ = said.Write([]byte(line + "\n"))
		if said.refusal() != want {
			t.Errorf("%.60q: %q", line, said.refusal())
		}
	}
}
