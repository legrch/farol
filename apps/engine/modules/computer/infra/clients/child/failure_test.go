//go:build darwin || linux

package child

import (
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAConnectorThatDoesNotRunOrStopGivesTheCode(t *testing.T) {
	for status, kind := range map[string]failure.Kind{
		"refused": failure.Refused,
		"unknown": failure.Unknown,
	} {
		engine, _ := connected(t, status+" with SOME_CODE", clientport.HostFacts{Home: "/home"})
		for name, err := range map[string]error{
			"start": engine.Connect(within(t)),
			"stop":  engine.Disconnect(within(t), time.Now()),
		} {
			said, ok := err.(*failure.Error)
			if !ok || said.Code() != "SOME_CODE" || failure.Of(err) != kind {
				t.Error(status, name, err)
			}
		}
	}
}

func TestARefusedHandshakeGivesTheCode(t *testing.T) {
	for code, kind := range map[string]failure.Kind{
		"PROFILE_BINDING_INVALID":  failure.Refused,
		"FRESH_SESSION_CLAIM_BUSY": failure.Refused,
		"STARTUP_UNCONFIRMED":      failure.Unknown,
		"PROFILE_CLEANUP_UNKNOWN":  failure.Unknown,
	} {
		engine, _ := start(t, "refusing "+code)
		_, err := engine.Greet(within(t))
		if said, ok := err.(*failure.Error); !ok || said.Code() != code || failure.Of(err) != kind {
			t.Fatal(code, err, failure.Of(err))
		}
		if left := exit(t, engine); left.Code != 1 || left.Signalled {
			t.Fatal(left)
		}
	}
}

func TestAnEngineThatLeavesWithoutAnswering(t *testing.T) {
	engine, said := start(t, "locked")
	if _, err := engine.Greet(within(t)); err == nil {
		t.Fatal("greeted")
	}
	if left := exit(t, engine); left != (clientport.EngineExit{
		Code:    1,
		Refusal: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
	}) {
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
