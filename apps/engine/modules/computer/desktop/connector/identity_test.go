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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The hub type-asserts the launch publisher on its endpoint, so the wrapper must
// keep every method the bare listener offers the hub.
var _ interface {
	Endpoint() domain.Endpoint
	Close(context.Context) error
	PublishLaunch(context.Context, []byte) (string, string, error)
} = Listener{}

// fillDistinct gives every string leaf its own value and every pointer its own
// storage, so a mapping that drops, swaps or aliases a field cannot round trip.
func fillDistinct(v reflect.Value, n *int) {
	switch v.Kind() {
	case reflect.String:
		*n++
		v.SetString("v" + strconv.Itoa(*n))
	case reflect.Struct:
		for i := range v.NumField() {
			fillDistinct(v.Field(i), n)
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillDistinct(v.Elem(), n)
	default:
		panic("unsupported kind " + v.Kind().String())
	}
}

func filled[T any]() T {
	var v T
	n := 0
	fillDistinct(reflect.ValueOf(&v).Elem(), &n)
	return v
}

func leafCount(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Struct:
		total := 0
		for i := range t.NumField() {
			total += leafCount(t.Field(i).Type)
		}
		return total
	case reflect.Pointer:
		return leafCount(t.Elem())
	default:
		return 1
	}
}

func roundTrip[W, D any](t *testing.T, name string, from func(W) D, to func(D) W) {
	t.Helper()
	original := filled[W]()
	if got := to(from(original)); !reflect.DeepEqual(got, original) {
		t.Fatalf("%s: wire to domain to wire changed the value; differing fields: %v", name, differing(got, original))
	}
	domain := filled[D]()
	if got := from(to(domain)); !reflect.DeepEqual(got, domain) {
		t.Fatalf("%s: domain to wire to domain changed the value; differing fields: %v", name, differing(got, domain))
	}
	if leafCount(reflect.TypeFor[W]()) != leafCount(reflect.TypeFor[D]()) {
		t.Fatalf("%s: wire and domain carry a different number of fields", name)
	}
}

func TestIdentityMappersRoundTripEveryField(t *testing.T) {
	roundTrip(t, "binding", BindingFromWire, BindingToWire)
	roundTrip(t, "endpoint", EndpointFromWire, EndpointToWire)
	roundTrip(t, "execution", ExecutionFromWire, ExecutionToWire)
	roundTrip(t, "publication", PublicationFromWire, PublicationToWire)
	roundTrip(t, "codex read", CodexReadFromWire, CodexReadToWire)
	roundTrip(t, "opened", OpenedFromWire, OpenedToWire)
}

func TestIdentityMappersKeepOptionalFieldsAbsent(t *testing.T) {
	for _, tc := range []struct {
		name string
		mask func(*wire.ComputerConnectorOpened)
	}{
		{"none", func(*wire.ComputerConnectorOpened) {}},
		{"codex read", func(o *wire.ComputerConnectorOpened) { o.CodexRead = nil }},
		{"launch file", func(o *wire.ComputerConnectorOpened) { o.LaunchFile = nil }},
		{"launch digest", func(o *wire.ComputerConnectorOpened) { o.LaunchSha256 = nil }},
		{"all", func(o *wire.ComputerConnectorOpened) { o.CodexRead, o.LaunchFile, o.LaunchSha256 = nil, nil, nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := filled[wire.ComputerConnectorOpened]()
			tc.mask(&original)
			domain := OpenedFromWire(original)
			if (domain.CodexRead == nil) != (original.CodexRead == nil) || (domain.LaunchFile == nil) != (original.LaunchFile == nil) || (domain.LaunchSHA256 == nil) != (original.LaunchSha256 == nil) {
				t.Fatal("wire to domain changed which optional fields are present")
			}
			back := OpenedToWire(domain)
			if !reflect.DeepEqual(back, original) {
				t.Fatalf("round trip changed the value; differing fields: %v", differing(back, original))
			}
			// Mapped values own their storage: a later change to one side never reaches the other.
			if back.LaunchFile != nil && (back.LaunchFile == original.LaunchFile || domain.LaunchFile == original.LaunchFile) {
				t.Fatal("mapped launch file shares storage with its source")
			}
			if back.CodexRead != nil && (back.CodexRead == original.CodexRead || domain.CodexRead == nil) {
				t.Fatal("mapped codex read shares storage with its source")
			}
		})
	}
}

func TestIdentityEqualityMatchesWire(t *testing.T) {
	binding := filled[wire.ComputerConnectorBinding]()
	execution := filled[wire.ComputerConnectorExecution]()
	publication := filled[wire.ComputerAuthorityPublication]()
	if BindingFromWire(binding) != BindingFromWire(binding) || ExecutionFromWire(execution) != ExecutionFromWire(execution) || PublicationFromWire(publication) != PublicationFromWire(publication) {
		t.Fatal("equal wire values map to unequal domain values")
	}
	for i := range reflect.TypeFor[wire.ComputerConnectorBinding]().NumField() {
		other := binding
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == binding) != (BindingFromWire(other) == BindingFromWire(binding)) {
			t.Fatalf("binding field %d: equality differs between wire and domain", i)
		}
	}
	for i := range reflect.TypeFor[wire.ComputerConnectorExecution]().NumField() {
		other := execution
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == execution) != (ExecutionFromWire(other) == ExecutionFromWire(execution)) {
			t.Fatalf("execution field %d: equality differs between wire and domain", i)
		}
	}
	for i := range reflect.TypeFor[wire.ComputerAuthorityPublication]().NumField() {
		other := publication
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == publication) != (PublicationFromWire(other) == PublicationFromWire(publication)) {
			t.Fatalf("publication field %d: equality differs between wire and domain", i)
		}
	}
}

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
	if got, want := listener.Endpoint(), (domain.Endpoint{Binding: BindingFromWire(nativeBinding()), SocketPath: path, Token: token}); got != want {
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

// differing names the fields whose values differ, never the values: a failure
// message must not carry a token or a socket path.
func differing(a, b any) []string {
	var names []string
	var walk func(path string, x, y reflect.Value)
	walk = func(path string, x, y reflect.Value) {
		switch x.Kind() {
		case reflect.Struct:
			for i := range x.NumField() {
				walk(path+"."+x.Type().Field(i).Name, x.Field(i), y.Field(i))
			}
		case reflect.Pointer:
			if x.IsNil() != y.IsNil() {
				names = append(names, path)
			} else if !x.IsNil() {
				walk(path, x.Elem(), y.Elem())
			}
		default:
			if !reflect.DeepEqual(x.Interface(), y.Interface()) {
				names = append(names, path)
			}
		}
	}
	walk("", reflect.ValueOf(a), reflect.ValueOf(b))
	return names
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

func TestSelectedReadIsReportedOnlyForASelection(t *testing.T) {
	if SelectedRead(nil) != nil {
		t.Fatal("a read without a selection")
	}
	selected := wire.TaskSelectedCodexReadSelection{Binding: wire.TaskBinding{Provider: "codex", HostId: "codex"}, Reference: wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}}
	if got := SelectedRead(&selected); got == nil || *got != CodexReadFromWire(selected) {
		t.Fatal("selection", got)
	}
}

func TestIdentityOfReadsTheBuildAndTheRootWhenCalled(t *testing.T) {
	build, owner := "early", "early"
	identity := IdentityOf(func() string { return build }, func() repo.PublicationIdentity {
		return repo.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: owner, ComputerID: "computer"}
	})
	build, owner = "build", "owner"
	want := client.ConnectorIdentity{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	if got := identity(); got != want {
		t.Fatal(got)
	}
}

func TestApprovalAsksTheAuthorityForTheWirePublication(t *testing.T) {
	want := domain.Publication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: "5", PublishOperationID: "6"}
	refusal := errors.New("refused")
	var asked wire.ComputerAuthorityPublication
	approval := Approval(func(_ context.Context, requested wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error) {
		asked = requested
		return nil, refusal
	})
	if out, err := approval(context.Background(), want); out != nil || err != refusal || asked != PublicationToWire(want) {
		t.Fatal(out, err, asked)
	}
}
