package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The connector's transport is made over the listener, so the wrapper must keep
// every method the bare listener offers it.
var _ interface {
	Address() (string, string)
	Close(context.Context) error
	Retire()
	PublishLaunch(context.Context, []byte) (string, string, error)
} = Listener{}

func TestAFailedStartIsUnavailable(t *testing.T) {
	if err := (Listener{}).Close(t.Context()); err != ErrUnavailable {
		t.Fatal("closing the endpoint of a failed start", err)
	}
	if file, digest, err := (Listener{}).PublishLaunch(t.Context(), []byte("{}")); err != ErrUnavailable || file != "" || digest != "" {
		t.Fatal("a failed start must refuse launch publication", err)
	}
	(Listener{}).Retire()
	if path, token := (Listener{}).Address(); path != "" || token != "" {
		t.Fatal("a failed start has an address", path, token)
	}
	// Nothing published serves nothing, whatever methods are offered.
	offered := map[string]envelope.Method{"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok"}, nil
	}}}
	listener, err := Listen(nil, nil)(t.Context(), nativeBinding(), offered)
	if err != ErrUnavailable || listener.Close(t.Context()) != ErrUnavailable {
		t.Fatal("a listener without a published list", err)
	}
}

func nativeBinding() wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{
		BuildId:             "native-build",
		ProfileId:           "native-profile",
		BackendGeneration:   "native-backend",
		RuntimeId:           "native-connector",
		ConnectorGeneration: "9007199254740993",
	}
}

// The socket greets the hello of exactly its own binding, and compares the token
// itself.
func TestTheSocketGreetsItsOwnBindingOnly(t *testing.T) {
	binding, token := nativeBinding(), strings.Repeat("a", 64)
	socket := socketOf(binding)
	if socket.BuildID != binding.BuildId || socket.ProfileID != binding.ProfileId || socket.Generation != binding.BackendGeneration ||
		socket.Root != "farol-mcp-" || socket.Socket != "computer.sock" || socket.Launch != "computer-go-launch.json" ||
		socket.Unavailable != ErrUnavailable || ErrUnavailable.Error() != "COMPUTER_CONNECTOR_UNAVAILABLE" {
		t.Fatal("the socket's names changed")
	}
	if !socket.Valid("/private/tmp/farol-mcp-1/computer.sock", token) || socket.Valid("", token) || socket.Valid("/private/tmp/farol-mcp-1/computer.sock", "short") {
		t.Fatal("the endpoint's shape changed")
	}
	raw, err := json.Marshal(wire.ComputerConnectorHello{
		Binding: binding,
		Token:   token,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, reply, ok := socket.Greet(raw)
	var bound wire.ComputerConnectorBinding
	if !ok || got != token || json.Unmarshal(reply, &bound) != nil || bound != binding {
		t.Fatal("its own hello was refused")
	}
	for i := range reflect.TypeFor[wire.ComputerConnectorBinding]().NumField() {
		other := binding
		field := reflect.ValueOf(&other).Elem().Field(i)
		field.SetString("7")
		raw, err := json.Marshal(wire.ComputerConnectorHello{
			Binding: other,
			Token:   token,
		})
		if err != nil || wire.Validate("ComputerConnectorHello", raw) != nil {
			t.Fatal("the fixture is malformed rather than mismatched", i)
		}
		if _, _, ok := socket.Greet(raw); ok {
			t.Error("greeted another binding", reflect.TypeFor[wire.ComputerConnectorBinding]().Field(i).Name)
		}
	}
	for _, raw := range []string{`{}`, `null`, strings.Replace(string(raw), `{`, `{"extra":true,`, 1), strings.Replace(string(raw), token, "short", 1)} {
		if _, _, ok := socket.Greet([]byte(raw)); ok {
			t.Error("greeted an invalid hello")
		}
	}
}

// startNative starts one real private listener and settles it at test end. The
// listener leaves its socket and launch file as evidence, so cleanup removes
// exactly those two paths and their root, and nothing else.
func startNative(t *testing.T, names ...string) Listener {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the real connector listener exists only on darwin")
	}
	ctx, cancel := context.WithCancel(context.Background())
	methods := map[string]envelope.Method{}
	for _, name := range names {
		methods[name] = envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			return &envelope.Outcome{Status: "ok"}, nil
		}}
	}
	listener, err := Listen(Published(), nil)(ctx, nativeBinding(), methods)
	if err != nil {
		cancel()
		t.Fatal("connector start failed; any partial endpoint is preserved", err)
	}
	socketPath, _ := listener.Address()
	root := filepath.Dir(socketPath)
	t.Cleanup(func() {
		cancel()
		closing, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := listener.Close(closing); err != nil {
			t.Errorf("listener settlement unknown; preserve the connector root: %v", reason(err))
			return
		}
		for _, name := range []string{"computer-go-launch.json", "computer.sock"} {
			if err := os.Remove(filepath.Join(root, name)); err != nil && !os.IsNotExist(err) {
				t.Errorf("cannot remove an owned path; preserve the connector root: %v", reason(err))
				return
			}
		}
		if err := os.Remove(root); err != nil {
			t.Errorf("owned root not empty or not removable; preserve it: %v", reason(err))
		}
	})
	return listener
}

// Local Claude has commands in a folder but none of Full access, and its
// endpoint opens with exactly those.
func TestTheEndpointOfLocalClaudeOpensWithItsCommands(t *testing.T) {
	methods := map[string]bool{}
	for name := range Published() {
		methods[name] = true
	}
	catalogue.Restrict(identity.ClaudeLocal, authority.Policy{
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Write, authority.Shell},
		Commands:     authority.WorkspaceCommands,
	}, methods)
	if !methods["computer.process.start"] || methods["computer.process.list"] || methods["computer.process.input"] {
		t.Fatal(methods)
	}
	startNative(t, slices.Sorted(maps.Keys(methods))...)
}

func TestListenerWrapsARealConnectorListener(t *testing.T) {
	listener := startNative(t, "computer.workspace.list")
	path, token := listener.Address()
	if inner, secret := listener.listener.Address(); path != inner || token != secret || path == "" || token == "" {
		t.Fatal("address changed by the wrapper")
	}
	data := []byte(`{"schema":"farol-go-connector/1"}` + "\n")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	file, digest, err := listener.PublishLaunch(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if digest != hex.EncodeToString(sum[:]) || filepath.Base(file) != "computer-go-launch.json" || filepath.Dir(file) != filepath.Dir(path) {
		t.Fatal("the publication is not beside the socket, or has another digest")
	}
	if written, err := os.ReadFile(file); err != nil || !bytes.Equal(written, data) {
		t.Fatal("published bytes differ from the request", reason(err))
	}
	if _, _, err := listener.PublishLaunch(ctx, data); err == nil {
		t.Fatal("the launch is published once; the wrapper must not reopen that window")
	}
}

// reason drops the path a filesystem error carries.
func reason(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}

func TestIDsAreFreshHostIdentifiers(t *testing.T) {
	first, err := IDs{}.NewID()
	second, again := IDs{}.NewID()
	if err != nil || again != nil || first == second || !envelope.ValidID(first) || !envelope.ValidID(second) {
		t.Fatal(first, second, err, again)
	}
}

// Every group and the two facts are either there or not. The groups and facts
// are asked in one order, a later group overrides an earlier one, and the first
// failure ends it with that error.
func TestSocketMethodsMergeTheGroupsOfOneSlot(t *testing.T) {
	names := []string{"workspace", "verification", "reads", "edits", "commands", "log"}
	// Bits 0..5 are the groups of names, then Editing and a selected shell.
	const editing, selected = 1 << 6, 1 << 7
	for present := range 1 << 8 {
		// failing is the group that fails, -1 for none.
		for failing := -1; failing < len(names); failing++ {
			var asked []string
			failure := errors.New("refused")
			group := func(i int) MethodGroup {
				if present&(1<<i) == 0 {
					return nil
				}
				return func() (map[string]envelope.Method, error) {
					asked = append(asked, names[i])
					var err error
					if i == failing {
						err = failure
					}
					// Each group offers its own name and the one every group offers.
					offered := func(context.Context, envelope.Request) (*envelope.Outcome, error) {
						return &envelope.Outcome{Code: names[i]}, nil
					}
					return map[string]envelope.Method{
						names[i]: {Handle: offered},
						"shared": {Handle: offered},
					}, err
				}
			}
			shell := shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
				return nil, nil, nil
			})
			merged, err := SocketMethods{
				Workspace:    group(0),
				Verification: group(1),
				Reads:        group(2),
				Editing:      func() bool { asked = append(asked, "editing"); return present&editing != 0 },
				Edits:        group(3),
				Selected: func() (capabilityport.ShellSelector, MethodGroup) {
					asked = append(asked, "selected")
					if present&selected == 0 {
						return nil, group(4)
					}
					return shell, group(4)
				},
				Log: group(5),
			}.Merge()

			var order, served []string
			var failed bool
			ask := func(i int) {
				if failed || present&(1<<i) == 0 {
					return
				}
				order, served, failed = append(order, names[i]), append(served, names[i]), i == failing
			}
			ask(0)
			ask(1)
			ask(2)
			if !failed {
				order = append(order, "editing")
				if present&editing != 0 {
					ask(3)
					if !failed {
						order = append(order, "selected")
						if present&selected != 0 {
							ask(4)
						}
					}
				}
			}
			ask(5)
			if !slices.Equal(asked, order) {
				t.Fatal(present, failing, "asked", asked, "want", order)
			}
			if failed {
				if merged != nil || err != failure {
					t.Fatal(present, failing, "failure", merged, err)
				}
				continue
			}
			want := len(served)
			if want > 0 {
				want++
				last, _ := merged["shared"].Handle(t.Context(), envelope.Request{})
				if last.Code != served[len(served)-1] {
					t.Fatal(present, "an earlier group overrode a later one", last.Code, served)
				}
			}
			if err != nil || merged == nil || len(merged) != want {
				t.Fatal(present, failing, "merged", merged, err)
			}
			for _, name := range served {
				if _, ok := merged[name]; !ok {
					t.Fatal(present, "lost", name)
				}
			}
		}
	}
}

func TestSocketMethodsWithoutTheReportOfEditsHaveNone(t *testing.T) {
	refuse := func() (map[string]envelope.Method, error) { return nil, errors.New("asked") }
	merged, err := SocketMethods{
		Edits:    refuse,
		Selected: func() (capabilityport.ShellSelector, MethodGroup) { return nil, refuse },
	}.Merge()
	if err != nil || len(merged) != 0 {
		t.Fatal(merged, err)
	}
}

func TestSocketMethodsPublishTheCommandsOfASelectedShellOnly(t *testing.T) {
	asked := errors.New("asked")
	selected := shellDouble(func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		t.Fatal("started during method binding")
		return nil, nil, nil
	})
	group := func() (map[string]envelope.Method, error) { return nil, asked }
	merge := func(shell capabilityport.ShellSelector, group MethodGroup) (map[string]envelope.Method, error) {
		return SocketMethods{Editing: func() bool { return true },
			Selected: func() (capabilityport.ShellSelector, MethodGroup) { return shell, group }}.Merge()
	}
	for name, without := range map[string]func() (map[string]envelope.Method, error){
		"no shell": func() (map[string]envelope.Method, error) { return merge(nil, group) },
		"no group": func() (map[string]envelope.Method, error) { return merge(selected, nil) },
	} {
		if merged, err := without(); err != nil || len(merged) != 0 {
			t.Fatal("a group that is not enabled", name, err)
		}
	}
	if _, err := merge(selected, group); err != asked {
		t.Fatal("another group", err)
	}
}

func TestOperations(t *testing.T) {
	id, err := (Operations{}).NewID()
	if err != nil || len(id) != 32 || !envelope.ValidID(id) {
		t.Fatal(id, err)
	}
}

type shellDouble func(context.Context, capabilityport.Execution, process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error)

func (s shellDouble) Select(ctx context.Context, params capabilityport.SelectShellParams) (*capabilityport.SelectShellResult, error) {
	prepared, workspace, err := s(ctx, params.Execution, params.Input)
	if err != nil {
		return nil, err
	}
	return &capabilityport.SelectShellResult{
		Prepared:  prepared,
		Workspace: workspace,
	}, nil
}
