package command_test

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// savedDocument is the settings of a first run, under serveComputer.
func savedDocument(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "settings-first-run.json"))
	var document map[string]any
	if err == nil {
		err = json.Unmarshal(raw, &document)
	}
	if err == nil {
		document["computer"].(map[string]any)["computerId"] = serveComputer
		raw, err = json.Marshal(document)
	}
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// checkedState is a private state directory holding these settings.
func checkedState(t *testing.T, settings []byte) string {
	t.Helper()
	state := serveDirectory(t)
	if err := os.WriteFile(filepath.Join(state, "config.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	return state
}

// checkAnswer starts the check over state, sends one handshake and closes stdin
// once it is answered.
func checkAnswer(t *testing.T, state string) (wire.Response, int, string) {
	t.Helper()
	body, err := json.Marshal(wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       boot.BuildID,
		ProfileId:     "settings-check",
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      "desktop-call:00000000-0000-4000-8000-000000000002:1",
		Method:  "core.handshake",
		Params:  wire.Call{Body: body},
	})
	if err != nil {
		t.Fatal(err)
	}
	stdin, send := io.Pipe()
	receive, stdout := io.Pipe()
	var diagnostics bytes.Buffer
	ended := make(chan int, 1)
	go func() {
		ended <- runEngine([]string{"serve", "--profile=settings-check", "--check-settings=" + state}, stdin, stdout, &diagnostics)
		_ = stdout.Close()
	}()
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
	if err := send.Close(); err != nil {
		t.Fatal(err)
	}
	code := <-ended
	return response, code, diagnostics.String()
}

func TestApplicationRunChecksSavedSettings(t *testing.T) {
	state := checkedState(t, savedDocument(t))
	before := profileFiles(t, state)
	response, code, diagnostics := checkAnswer(t, state)
	if code != 0 || diagnostics != "" || response.Error != nil || response.Result == nil {
		t.Fatalf("%d %q %+v", code, diagnostics, response)
	}
	var identity wire.Identity
	if err := json.Unmarshal(response.Result.Data, &identity); err != nil {
		t.Fatal(err)
	}
	if identity.BuildId != boot.BuildID || identity.ProfileId != "settings-check" || len(identity.BackendGeneration) != 32 ||
		strings.Trim(identity.BackendGeneration, "0123456789abcdef") != "" ||
		!slices.Equal(identity.Capabilities, []string{"core.status"}) ||
		identity.SavedSettings != nil || identity.ProfileMutations != nil {
		t.Fatalf("%+v", identity)
	}
	if after := profileFiles(t, state); !maps.Equal(before, after) {
		t.Fatalf("the check changed the state directory: %q, now %q", before, after)
	}
}

func TestApplicationRunRefusesDamagedSettings(t *testing.T) {
	state := checkedState(t, []byte("{"))
	before := profileFiles(t, state)
	response, code, diagnostics := checkAnswer(t, state)
	if code != 1 || diagnostics != "farol backend: SETTINGS_CORRUPT\n" || response.Error == nil || response.Error.Message != "SETTINGS_CORRUPT" {
		t.Fatalf("%d %q %+v", code, diagnostics, response)
	}
	if after := profileFiles(t, state); !maps.Equal(before, after) {
		t.Fatalf("the check changed the state directory: %q, now %q", before, after)
	}
}
