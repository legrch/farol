//go:build unix

package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

// configuration is a valid one, with a key file whose content must never leave
// it.
func (h *harness) configuration() clientport.TunnelConfiguration {
	h.t.Helper()
	key := filepath.Join(h.root, "control-plane-api-key")
	must(h.t, os.WriteFile(key, []byte("sk-test-never-disclosed"), 0o600))
	return clientport.TunnelConfiguration{
		Executable:          h.start.Executable,
		TunnelID:            "tun_1",
		CredentialReference: "file:" + key,
		MCP: clientport.TunnelMCP{
			Program:        "/opt/farol",
			Command:        "computer-mcp",
			LaunchContract: h.root + "/launch.json",
		},
	}
}

func (h *harness) arguments() []string {
	content, err := os.ReadFile(filepath.Join(h.root, "arguments"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(h.t, err)
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

func TestConfigurePassesTheKeyOnlyByReference(t *testing.T) {
	h := newHarness(t, "ready")
	configuration := h.configuration()
	must(t, h.supervisor.Configure(context.Background(), configuration))
	want, err := argument.ConfigureArguments(place.ProfileRoot(h.root), "tun_1", configuration.CredentialReference, configuration.MCP)
	must(t, err)
	if got := h.arguments(); !slices.Equal(got, want) || !slices.Contains(got, configuration.CredentialReference) {
		t.Fatalf("arguments %q", got)
	}
	said := reported(h)
	h.ready()
	h.write("command", "fail")
	must(t, h.supervisor.Stop())
	failed := h.supervisor.Configure(context.Background(), configuration)
	if failed == nil {
		t.Fatal("a failing configuration succeeded")
	}
	reports, err := json.Marshal(said.all())
	must(t, err)
	if strings.Contains(h.read("arguments")+h.read("environment")+failed.Error()+string(reports), "never-disclosed") {
		t.Fatal("the key left its file")
	}
}

// A check that first refuses when asked last, right before the write, runs
// nothing and latches nothing.
func TestConfigureRunsNothingOnceWithdrawnAtDispatch(t *testing.T) {
	h := newHarness(t, "ready")
	configuration := h.configuration()
	checks := 0
	configuration.Check = func(context.Context) error {
		if checks++; checks == 2 {
			return errors.New("closed")
		}
		return nil
	}
	before := len(h.arguments())
	if err := h.supervisor.Configure(context.Background(), configuration); !errors.Is(err, errWithdrawn) {
		t.Fatal(err)
	}
	if len(h.arguments()) != before || h.supervisor.State().Unresolved {
		t.Fatal(h.arguments(), h.supervisor.State())
	}
}

// Nothing is run, and nothing latches, for a refused configuration or check.
func TestConfigureAndDoctorRefuseBeforeAnyCommand(t *testing.T) {
	h := newHarness(t, "ready")
	ctx := context.Background()
	valid := h.configuration()
	refused := func(configuration clientport.TunnelConfiguration, want error) {
		t.Helper()
		if err := h.supervisor.Configure(ctx, configuration); !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Errorf("%v: %v", want, err)
		}
	}
	refusedAs := func(configuration clientport.TunnelConfiguration, code string) {
		t.Helper()
		refusal(t, code, h.supervisor.Configure(ctx, configuration), code)
	}
	changed := func(change func(*clientport.TunnelConfiguration)) clientport.TunnelConfiguration {
		configuration := valid
		change(&configuration)
		return configuration
	}
	closed := func(context.Context) error { return errors.New("closed") }
	refused(changed(func(c *clientport.TunnelConfiguration) { c.Check = closed }), errWithdrawn)
	refused(changed(func(c *clientport.TunnelConfiguration) { c.Executable.Path = "client" }), errExecutableInvalid)
	refused(changed(func(c *clientport.TunnelConfiguration) { c.Executable.SHA256 = strings.Repeat("0", 64) }), executable.ErrSelectionStale)
	refusedAs(changed(func(c *clientport.TunnelConfiguration) { c.TunnelID = "a b" }), "CONNECTOR_TUNNEL_ID_INVALID")
	refusedAs(changed(func(c *clientport.TunnelConfiguration) { c.CredentialReference = "sk-test" }), "CONNECTOR_CREDENTIAL_REFERENCE_INVALID")
	refusedAs(changed(func(c *clientport.TunnelConfiguration) { c.MCP.Program = "farol" }), "CONNECTOR_MCP_COMMAND_INVALID")

	for doctor, want := range map[*clientport.TunnelDoctor]error{
		{
			Executable: h.start.Executable,
			Check:      closed,
		}: errWithdrawn,
		{Executable: tunnel.Executable{Path: "client"}}: errExecutableInvalid,
		{Executable: tunnel.Executable{
			Path:   h.start.Executable.Path,
			SHA256: valid.Executable.SHA256[1:] + "0",
		}}: executable.ErrSelectionStale,
	} {
		if err := h.supervisor.Doctor(ctx, *doctor); !errors.Is(err, want) {
			t.Errorf("doctor %v: %v", want, err)
		}
	}
	if h.arguments() != nil || h.supervisor.State().Unresolved {
		t.Fatalf("ran %q", h.arguments())
	}
}

// After a command that may have written the profile no other one is run.
func TestConfigureNeverRepeatsAfterAnUnknownOutcome(t *testing.T) {
	for _, mode := range []string{"fail", "hang", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, "ready")
			configuration := h.configuration()
			h.write("command", mode)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "hang" {
				h.supervisor.limits.configure = 500 * time.Millisecond
			}
			if mode == "cancelled" {
				h.write("command", "hang")
				go func() {
					eventually(func() bool { _, ok := h.pid("client.pid"); return ok })
					cancel()
				}()
			}
			err := h.supervisor.Configure(ctx, configuration)
			if !errors.Is(err, errConfigureUnknown) || failure.Of(err) != failure.Unknown {
				t.Fatalf("configure: %v", err)
			}
			ran := len(h.arguments())
			h.write("command", "")
			configuration.TunnelID = "another"
			if err := h.supervisor.Configure(context.Background(), configuration); !errors.Is(err, errConfigureUnknown) || len(h.arguments()) != ran {
				t.Fatalf("second configure: %v", err)
			}
			state := h.supervisor.State()
			if !state.Unresolved || state.Running {
				t.Fatalf("state: %+v", state)
			}
			if err := h.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) {
				t.Fatalf("stop: %v", err)
			}
		})
	}
}

// A launch the system refused wrote nothing; any other failed launch may have.
func TestConfigureSeparatesARefusedLaunch(t *testing.T) {
	h := newHarness(t, "ready")
	configuration := h.configuration()
	must(t, os.WriteFile(configuration.Executable.Path, []byte("#!/nonexistent\n"), 0o700))
	configuration.Executable.SHA256 = digestOf(t, configuration.Executable.Path)
	for range 2 {
		err := h.supervisor.Configure(context.Background(), configuration)
		if !errors.Is(err, errConfigureFailed) || failure.Of(err) != failure.Refused {
			t.Fatalf("configure: %v", err)
		}
	}
	h.supervisor.system.run = func(context.Context, process.Command) (bool, error) { return false, syscall.EACCES }
	if err := h.supervisor.Configure(context.Background(), configuration); !errors.Is(err, errConfigureFailed) {
		t.Fatal(err)
	}
	// A process that existed is never a refused launch, whatever it failed with.
	h.supervisor.system.run = func(context.Context, process.Command) (bool, error) { return true, syscall.ENOENT }
	if err := h.supervisor.Configure(context.Background(), configuration); !errors.Is(err, errConfigureUnknown) {
		t.Fatal(err)
	}
}
