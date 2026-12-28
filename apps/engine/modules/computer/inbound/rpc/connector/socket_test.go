package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
)

// The hub type-asserts the launch publisher on its endpoint, so the wrapper must
// keep every method the bare listener offers the hub.
var _ interface {
	Endpoint() domain.Endpoint
	Close(context.Context) error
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
	return wire.ComputerConnectorBinding{BuildId: "native-build", ProfileId: "native-profile", BackendGeneration: "native-backend", RuntimeId: "native-connector", ConnectorGeneration: "9007199254740993"}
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
	raw, err := json.Marshal(wire.ComputerConnectorHello{Binding: binding, Token: token})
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
		raw, err := json.Marshal(wire.ComputerConnectorHello{Binding: other, Token: token})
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
func startNative(t *testing.T) Listener {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the real connector listener exists only on darwin")
	}
	ctx, cancel := context.WithCancel(context.Background())
	started, err := Listen(Published(), nil)(ctx, nativeBinding(), map[string]envelope.Method{"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok"}, nil
	}}})
	if err != nil {
		cancel()
		t.Fatal("connector start failed; any partial endpoint is preserved", err)
	}
	listener := started.(Listener)
	root := filepath.Dir(listener.Endpoint().SocketPath)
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

func TestListenerWrapsARealConnectorListener(t *testing.T) {
	listener := startNative(t)
	path, token := listener.listener.Address()
	if got, want := listener.Endpoint(), (domain.Endpoint{Binding: mapping.BindingFromWire(nativeBinding()), SocketPath: path, Token: token}); got != want {
		t.Fatal("endpoint changed by the wrapper")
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
