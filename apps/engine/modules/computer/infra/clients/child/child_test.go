//go:build darwin || linux

package child

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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
		response := wire.Response{
			Jsonrpc: "2.0",
			Id:      &request.Id,
		}
		outcome := &wire.Outcome{
			Status:    "ok",
			RequestId: request.Id,
			Context: wire.Context{
				ProfileId:         "p",
				BackendGeneration: "g",
			},
			OperationId: request.Params.OperationId,
		}
		switch request.Method {
		case "core.handshake":
			outcome.Data, _ = json.Marshal(wire.Identity{
				ProtocolMajor:     wire.ProtocolMajor,
				ProtocolMinor:     wire.ProtocolMinor,
				BuildId:           build,
				ProfileId:         "p",
				BackendGeneration: "g",
				Capabilities:      []string{"core.status"},
				MaxFrameBytes:     ipc.MaxFrameBytes,
			})
		case "core.fresh.close":
			outcome.Data = json.RawMessage(`{"drained":` + map[bool]string{
				true:  "false",
				false: "true",
			}[part == "held"] + `}`)
		case "computer.desktop.facts":
			outcome.Data = json.RawMessage(`{"applied":` + map[bool]string{
				true:  "false",
				false: "true",
			}[part == "stale"] + `}`)
		case "computer.connector.start", "computer.connector.stop":
			answer := map[string]any{
				"status": "done",
				"state":  json.RawMessage(document),
			}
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
		if strings.HasPrefix(part, "refusing ") {
			response.Error = &wire.Fault{
				Code:    -32001,
				Message: strings.TrimPrefix(part, "refusing "),
			}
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
		if strings.HasPrefix(part, "refusing ") {
			return 1
		}
	}
}

func start(t *testing.T, part string) (clientport.Engine, *bytes.Buffer) {
	t.Helper()
	t.Setenv(played, part)
	t.Setenv("SSL_CERT_FILE", "/elsewhere")
	said := &bytes.Buffer{}
	engine, err := Client{
		BuildID:    build,
		Executable: os.Args[0],
	}.Start(clientport.EngineLaunch{
		StateDirectory: "/state",
		Home:           "/home",
		Diagnostics:    said,
	})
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

func exit(t *testing.T, engine clientport.Engine) clientport.EngineExit {
	t.Helper()
	select {
	case <-engine.Exited():
		return engine.Exit()
	case <-time.After(20 * time.Second):
		t.Fatal("the engine did not leave")
		return clientport.EngineExit{}
	}
}

// connected is an engine that was asked to run its connector up to its start.
func connected(t *testing.T, part string, facts clientport.HostFacts) (clientport.Engine, *bytes.Buffer) {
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
