package socket

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/server"
)

// errTestOwner is the refusal of the owner these tests play.
var errTestOwner = errors.New("refused by the listener's owner")

// What the played owner decides: its binding, its hello and its endpoint.
type testBinding struct {
	BuildId             string `json:"buildId"`
	ProfileId           string `json:"profileId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeId           string `json:"runtimeId"`
	ConnectorGeneration string `json:"connectorGeneration"`
}
type testHello struct {
	Binding testBinding `json:"binding"`
	Token   string      `json:"token"`
}
type testEndpoint struct {
	Binding    testBinding
	SocketPath string
	Token      string
}

// testConfig is a listener of the played owner as a test spells it.
type testConfig struct {
	Endpoint testEndpoint
	Methods  map[string]envelope.Method
	Sessions Sessions
}

func (c testConfig) listener() listenerConfig {
	return listenerConfig{
		endpoint:  ownedBy(c.Endpoint.Binding),
		path:      c.Endpoint.SocketPath,
		token:     c.Endpoint.Token,
		published: testPublished(),
		methods:   c.Methods,
		sessions:  c.Sessions,
	}
}

func ownedBy(binding testBinding) Endpoint {
	return Endpoint{
		BuildID:    binding.BuildId,
		ProfileID:  binding.ProfileId,
		Generation: binding.BackendGeneration,
		Root:       "farol-mcp-",
		Socket:     "computer.sock",
		Launch:     "computer-go-launch.json",
		Valid: func(path, token string) bool {
			secret, err := hex.DecodeString(token)
			return err == nil && len(secret) == 32 && filepath.IsAbs(path) && filepath.Clean(path) == path
		},
		Greet: func(raw []byte) (string, []byte, bool) {
			var hello testHello
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&hello) != nil || hello.Binding != binding {
				return "", nil, false
			}
			reply, err := json.Marshal(binding)
			return hello.Token, reply, err == nil
		},
		Unavailable: errTestOwner,
	}
}

func nativeBinding() testBinding {
	return testBinding{
		BuildId:             "native-build",
		ProfileId:           "native-profile",
		BackendGeneration:   "native-backend",
		RuntimeId:           "native-connector",
		ConnectorGeneration: "9007199254740993",
	}
}

// testPublished is a list with each kind of requirement; the names are data.
func testPublished() Published {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	published := Published{
		"computer.workspace.list":         nil,
		"computer.connector.verification": nil,
	}
	for _, name := range process {
		published[name] = process
	}
	for _, name := range reads {
		published[name] = nil
	}
	for _, name := range []string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"} {
		published[name] = reads
	}
	return published
}

// testCallID names the n-th ordinary request on a connection of these tests.
func testCallID(n uint64) string {
	return fmt.Sprintf("desktop-call:b0000000-0000-4000-8000-000000000002:%d", n)
}

func testText(value string) *string { return &value }

// In-memory pipes qualify framing/authentication only, not filesystem modes,
// OS peer credentials, native sockets, module authority or app/MCP composition.
func connectorFixture(t *testing.T, readMethods ...string) (net.Conn, testConfig, *atomic.Int32, <-chan error) {
	t.Helper()
	client, host := net.Pipe()
	binding := testBinding{
		BuildId:             "build",
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           "connector-runtime",
		ConnectorGeneration: "9007199254740993",
	}
	calls := &atomic.Int32{}
	config := testConfig{
		Endpoint: testEndpoint{
			Binding:    binding,
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: map[string]envelope.Method{"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			calls.Add(1)
			return &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`{}`),
			}, nil
		}}},
	}
	for _, name := range readMethods {
		config.Methods[name] = config.Methods["computer.workspace.list"]
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { done <- serveConnection(ctx, host, config.listener()) }()
	t.Cleanup(func() { cancel(); _ = client.Close() })
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	return client, config, calls, done
}

func TestAListenerServesPublishedMethodsAlone(t *testing.T) {
	handler := envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{
			Status: "ok",
			Data:   json.RawMessage(`{}`),
		}, nil
	}}
	config := testConfig{
		Endpoint: testEndpoint{
			Binding:    nativeBinding(),
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: map[string]envelope.Method{},
	}
	for name := range testPublished() {
		config.Methods[name] = handler
	}
	if validateListener(config.listener()) != nil {
		t.Fatal("the complete published set was refused")
	}
	// The wire knows every published name, and every other wire name is refused.
	for _, name := range wire.MethodNames() {
		if _, published := config.Methods[name]; published {
			continue
		}
		if validateListener(testConfig{
			Endpoint: config.Endpoint,
			Methods:  map[string]envelope.Method{name: handler},
		}.listener()) == nil {
			t.Fatal("unpublished method accepted", name)
		}
	}
	for name := range config.Methods {
		if !wire.KnownMethod(name) {
			t.Fatal("published method is not on the wire", name)
		}
	}
	one := testConfig{
		Endpoint: config.Endpoint,
		Methods:  map[string]envelope.Method{"computer.workspace.list": handler},
	}
	for name, change := range map[string]func(*listenerConfig){
		"no list": func(c *listenerConfig) { c.published = nil },
		"an unknown name": func(c *listenerConfig) {
			c.published = Published{"no.such.method": nil}
			c.methods = map[string]envelope.Method{"no.such.method": handler}
		},
		"no methods":         func(c *listenerConfig) { c.methods = nil },
		"no refusal":         func(c *listenerConfig) { c.endpoint.Unavailable = nil },
		"no greeting":        func(c *listenerConfig) { c.endpoint.Greet = nil },
		"no shape":           func(c *listenerConfig) { c.endpoint.Valid = nil },
		"another shape":      func(c *listenerConfig) { c.token = "short" },
		"no socket":          func(c *listenerConfig) { c.endpoint.Socket = "" },
		"a socket elsewhere": func(c *listenerConfig) { c.endpoint.Socket = "../computer.sock" },
		"a launch elsewhere": func(c *listenerConfig) { c.endpoint.Launch = "/launch.json" },
		"one file for both":  func(c *listenerConfig) { c.endpoint.Launch = c.endpoint.Socket },
		"a parent directory": func(c *listenerConfig) { c.endpoint.Root = ".." },
		"a pattern":          func(c *listenerConfig) { c.endpoint.Root = "farol-*-" },
	} {
		changed := one.listener()
		change(&changed)
		if validateListener(changed) == nil {
			t.Error("listener accepted with", name)
		}
	}
	if validateListener(one.listener()) != nil {
		t.Fatal("one published method was refused")
	}
}

func TestPublishJoinsListsAndRefusesANameGivenTwice(t *testing.T) {
	if joined, err := Publish(); err != nil || joined == nil || len(joined) != 0 {
		t.Fatal("no list opened something", joined, err)
	}
	first := Published{"computer.process.start": {"computer.process.read"}}
	joined, err := Publish(first, nil, Published{"computer.workspace.list": nil})
	if err != nil || len(joined) != 2 || !slices.Equal(joined["computer.process.start"], []string{"computer.process.read"}) {
		t.Fatal("lists were not joined", joined, err)
	}
	joined["computer.process.start"][0] = "changed"
	if first["computer.process.start"][0] != "computer.process.read" {
		t.Fatal("the joined list shares a module's own")
	}
	var conflict *envelope.MethodConflictError
	if joined, err := Publish(first, first); joined != nil || !errors.As(err, &conflict) || conflict.Name != "computer.process.start" {
		t.Fatal("a name given twice was published", joined, err)
	}
}

func TestConnectionVerificationObservationHandshakeAndReadOnlyDispatch(t *testing.T) {
	testConnectionVerificationReadOnly(t, "computer.connector.verification")
}
func TestConnectionHandoffStatusHandshakeAndReadOnlyDispatch(t *testing.T) {
	testConnectionVerificationReadOnly(t, "task.handoff.status")
}
func testConnectionVerificationReadOnly(t *testing.T, method string) {
	t.Helper()
	client, config, calls, done := connectorFixture(t, method)
	writeConnectorJSON(t, client, testHello{
		Binding: config.Endpoint.Binding,
		Token:   config.Endpoint.Token,
	})
	var authenticated testBinding
	readConnectorJSON(t, client, &authenticated)
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(1),
		"method":  "core.handshake",
		"params": map[string]any{"body": wire.Handshake{
			ProtocolMajor: wire.ProtocolMajor,
			ProtocolMinor: wire.ProtocolMinor,
			BuildId:       "build",
			ProfileId:     "profile",
		}},
	})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	if reply.Result == nil || reply.Result.Status != "ok" {
		t.Fatal("observation config failed handshake")
	}
	var identity wire.Identity
	if json.Unmarshal(reply.Result.Data, &identity) != nil || !slices.Contains(identity.Capabilities, method) {
		t.Fatal("missing observation capability")
	}
	ctx := reply.Result.Context
	for i, operation := range []string{"", "forbidden-effect"} {
		params := map[string]any{
			"context": ctx,
			"body":    map[string]any{},
		}
		if operation != "" {
			params["operationId"] = operation
		}
		writeConnectorJSON(t, client, map[string]any{
			"jsonrpc": "2.0",
			"id":      testCallID(uint64(i) + 2),
			"method":  method,
			"params":  params,
		})
		readConnectorJSON(t, client, &reply)
		if i == 0 && (reply.Result == nil || reply.Result.Status != "ok") {
			t.Fatalf("read-only observation failed: %+v", reply)
		}
		if i == 1 && reply.Error == nil && (reply.Result == nil || reply.Result.Status == "ok") {
			t.Fatalf("effect-like observation accepted: %+v", reply)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("effect-like observation reached handler")
	}
	_ = client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func writeConnectorJSON(t *testing.T, w io.Writer, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = ipc.WriteFrame(w, raw); err != nil {
		t.Fatal(err)
	}
}
func readConnectorJSON(t *testing.T, r io.Reader, value any) {
	t.Helper()
	raw, err := ipc.ReadFrame(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, value); err != nil {
		t.Fatal(err)
	}
}
func TestConnectionAuthThenCanonicalHandshakeAndClosedRoutes(t *testing.T) {
	client, config, calls, done := connectorFixture(t)
	writeConnectorJSON(t, client, testHello{
		Binding: config.Endpoint.Binding,
		Token:   config.Endpoint.Token,
	})
	var authenticated testBinding
	readConnectorJSON(t, client, &authenticated)
	if authenticated != config.Endpoint.Binding {
		t.Fatal("crossed auth acknowledgement")
	}
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(1),
		"method":  "core.handshake",
		"params": map[string]any{"body": wire.Handshake{
			ProtocolMajor: wire.ProtocolMajor,
			ProtocolMinor: wire.ProtocolMinor,
			BuildId:       "build",
			ProfileId:     "profile",
		}},
	})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	if reply.Result == nil || reply.Result.Status != "ok" || reply.Result.Context != (wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "backend",
	}) {
		t.Fatal("missing canonical handshake")
	}
	var identity wire.Identity
	if json.Unmarshal(reply.Result.Data, &identity) != nil || len(identity.Capabilities) != 2 {
		t.Fatal("unexpected exposed capabilities")
	}
	for i, method := range []string{"computer.workspace.list", "computer.settings.document.publish"} {
		id := testCallID(uint64(i) + 2)
		params := map[string]any{
			"context": reply.Result.Context,
			"body":    map[string]any{},
		}
		if i == 1 {
			params["operationId"] = "not-owned"
		}
		writeConnectorJSON(t, client, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		readConnectorJSON(t, client, &reply)
		if reply.Result == nil || i == 0 && reply.Result.Status != "ok" || i == 1 && reply.Result.Status != "unavailable" {
			t.Fatal("route exposure mismatch")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected module dispatch")
	}
	_ = client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestConnectionWrongBindingOrSecretNeverReachesModule(t *testing.T) {
	for _, field := range []string{"token", "build", "profile", "backend", "runtime", "generation"} {
		t.Run(field, func(t *testing.T) {
			client, config, calls, done := connectorFixture(t)
			hello := testHello{
				Binding: config.Endpoint.Binding,
				Token:   config.Endpoint.Token,
			}
			switch field {
			case "token":
				hello.Token = strings.Repeat("b", 64)
			case "build":
				hello.Binding.BuildId = "other"
			case "profile":
				hello.Binding.ProfileId = "other"
			case "backend":
				hello.Binding.BackendGeneration = "other"
			case "runtime":
				hello.Binding.RuntimeId = "other"
			case "generation":
				hello.Binding.ConnectorGeneration = "9007199254740994"
			}
			writeConnectorJSON(t, client, hello)
			if _, err := ipc.ReadFrame(client); err == nil {
				t.Fatal("wrong identity authenticated")
			}
			if err := <-done; err != errTestOwner || calls.Load() != 0 {
				t.Fatal("wrong identity reached module")
			}
		})
	}
}
func TestConnectionBoundsHelloBeforeBodyAllocation(t *testing.T) {
	for _, size := range []uint32{0, 8193, 1048576, ^uint32(0)} {
		t.Run(string(rune(size%20+'a')), func(t *testing.T) {
			client, _, calls, done := connectorFixture(t)
			var header [4]byte
			binary.BigEndian.PutUint32(header[:], size)
			if _, err := client.Write(header[:]); err != nil {
				t.Fatal(err)
			}
			if _, err := ipc.ReadFrame(client); err == nil {
				t.Fatal("oversized hello accepted")
			}
			if err := <-done; err != errTestOwner || calls.Load() != 0 {
				t.Fatal("invalid auth dispatched")
			}
		})
	}
}
func TestConnectionRejectsDuplicateHelloAndAuthorityRegistration(t *testing.T) {
	client, config, calls, done := connectorFixture(t)
	raw, _ := json.Marshal(testHello{
		Binding: config.Endpoint.Binding,
		Token:   config.Endpoint.Token,
	})
	raw = append([]byte(`{"token":"`+config.Endpoint.Token+`",`), raw[1:]...)
	if err := ipc.WriteFrame(client, raw); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != errTestOwner || calls.Load() != 0 {
		t.Fatal("duplicate accepted")
	}
	config.Methods["computer.settings.document.publish"] = config.Methods["computer.workspace.list"]
	if validateListener(config.listener()) == nil {
		t.Fatal("authority issuer exposed to MCP")
	}
}

func TestConnectorProcessSlicePreflight(t *testing.T) {
	handler := envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{
			Status: "ok",
			Data:   json.RawMessage(`{}`),
		}, nil
	}}
	config := testConfig{
		Endpoint: testEndpoint{
			Binding: testBinding{
				BuildId:             "build",
				ProfileId:           "profile",
				BackendGeneration:   "backend",
				RuntimeId:           "runtime",
				ConnectorGeneration: "1",
			},
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: map[string]envelope.Method{
			"computer.workspace.list": handler,
			"computer.process.start":  handler,
			"computer.process.read":   handler,
			"computer.process.cancel": handler,
		},
	}
	if err := validateListener(config.listener()); err != nil {
		t.Fatal("complete trusted process slice rejected", err)
	}
	for _, name := range []string{"computer.process.start", "computer.process.read", "computer.process.cancel"} {
		delete(config.Methods, name)
		if validateListener(config.listener()) != errTestOwner {
			t.Fatal("partial process slice accepted", name)
		}
		config.Methods[name] = envelope.Method{}
		if validateListener(config.listener()) != errTestOwner {
			t.Fatal("empty process handler accepted", name)
		}
		config.Methods[name] = handler
	}
	config.Methods["computer.settings.document.publish"] = handler
	if validateListener(config.listener()) != errTestOwner {
		t.Fatal("process slice exposed authority issuer")
	}
}

func TestConnectorProcessSliceHandshake(t *testing.T) {
	// Real framing and handshake with in-memory pipe/handlers only.
	// This does not execute a process or qualify native endpoint permissions.
	client, config, calls, done := connectorFixture(t, "computer.process.start", "computer.process.read", "computer.process.cancel")
	writeConnectorJSON(t, client, testHello{
		Binding: config.Endpoint.Binding,
		Token:   config.Endpoint.Token,
	})
	var binding testBinding
	readConnectorJSON(t, client, &binding)
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(1),
		"method":  "core.handshake",
		"params": map[string]any{"body": wire.Handshake{
			ProtocolMajor: wire.ProtocolMajor,
			ProtocolMinor: wire.ProtocolMinor,
			BuildId:       "build",
			ProfileId:     "profile",
		}},
	})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	if reply.Result == nil || reply.Result.Status != "ok" {
		t.Fatal("process handshake failed")
	}
	var identity wire.Identity
	if json.Unmarshal(reply.Result.Data, &identity) != nil {
		t.Fatal("invalid identity")
	}
	for _, name := range []string{"computer.process.start", "computer.process.read", "computer.process.cancel"} {
		if !slices.Contains(identity.Capabilities, name) {
			t.Fatal("process capability missing", name)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("handshake invoked process handler")
	}
	_ = client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConnectorHandoffEffectsNeedEveryHandoffRead(t *testing.T) {
	handler := envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{
			Status: "ok",
			Data:   json.RawMessage(`{}`),
		}, nil
	}}
	endpoint := testEndpoint{
		Binding: testBinding{
			BuildId:             "build",
			ProfileId:           "profile",
			BackendGeneration:   "backend",
			RuntimeId:           "runtime",
			ConnectorGeneration: "1",
		},
		SocketPath: "/private/tmp/fixture.sock",
		Token:      strings.Repeat("a", 64),
	}
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	methods := map[string]envelope.Method{}
	for _, name := range reads {
		methods[name] = handler
		config := testConfig{
			Endpoint: endpoint,
			Methods:  map[string]envelope.Method{name: handler},
		}
		if wire.RequiresOperationID(name) || validateListener(config.listener()) != nil {
			t.Fatal("a read is not served alone", name)
		}
	}
	for _, effect := range []string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"} {
		if !wire.RequiresOperationID(effect) {
			t.Fatal("effect without an operation identity", effect)
		}
		config := testConfig{
			Endpoint: endpoint,
			Methods:  maps.Clone(methods),
		}
		config.Methods[effect] = handler
		if validateListener(config.listener()) != nil {
			t.Fatal("effect with its reads refused", effect)
		}
		for _, read := range reads {
			delete(config.Methods, read)
			if validateListener(config.listener()) != errTestOwner {
				t.Fatal("effect accepted without a read", effect, read)
			}
			config.Methods[read] = envelope.Method{}
			if validateListener(config.listener()) != errTestOwner {
				t.Fatal("effect accepted with an empty read", effect, read)
			}
			config.Methods[read] = handler
		}
	}
}

// Test-only closure assertion shared with the Darwin fixture. Controlled
// readers below qualify framing/assertion logic, not native socket lifetime.
func connectorCloseProof(reader io.Reader, canceled *wire.Request) error {
	observed := &connectorProofCountingReader{reader: reader}
	frame, err := ipc.ReadFrame(observed)
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
		if observed.read != 0 {
			return errors.New("partial frame before stream termination")
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("stream did not terminate with EOF/reset: %w", err)
	}
	if canceled == nil || canceled.Params.Context == nil {
		return errors.New("unexpected frame before stream termination")
	}
	if err := ipc.ValidateJSON(frame); err != nil {
		return fmt.Errorf("ambiguous cancellation response: %w", err)
	}
	if err := wire.Validate("Response", frame); err != nil {
		return fmt.Errorf("invalid cancellation response: %w", err)
	}
	var response wire.Response
	if err := json.Unmarshal(frame, &response); err != nil {
		return err
	}
	result := response.Result
	if response.Jsonrpc != "2.0" || response.Error != nil || response.Id == nil || *response.Id != canceled.Id ||
		result == nil || result.RequestId != canceled.Id || result.Context != *canceled.Params.Context ||
		result.Status != "unknown" || result.Code == nil || *result.Code != "owner_outcome_unknown" || len(result.Data) != 0 {
		return errors.New("crossed or nonterminal cancellation response")
	}
	if (result.OperationId == nil) != (canceled.Params.OperationId == nil) ||
		(result.OperationId != nil && *result.OperationId != *canceled.Params.OperationId) {
		return errors.New("crossed cancellation operation identity")
	}
	// Only one exact original owner response is permitted. A second complete or
	// partial frame, timeout or other error is not confirmed stream termination.
	observed.read = 0
	_, err = ipc.ReadFrame(observed)
	if observed.read != 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET)) {
		return fmt.Errorf("stream did not terminate after cancellation with EOF/reset: %v", err)
	}
	return nil
}

type connectorProofCountingReader struct {
	reader io.Reader
	read   int
}

func (r *connectorProofCountingReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	r.read += n
	return n, err
}

type connectorProofReader struct {
	*bytes.Reader
	end error
}

func (r connectorProofReader) Read(buffer []byte) (int, error) {
	n, err := r.Reader.Read(buffer)
	if errors.Is(err, io.EOF) {
		return n, r.end
	}
	return n, err
}

func connectorProofRequest() wire.Request {
	return wire.Request{
		Jsonrpc: "2.0",
		Id:      testCallID(2),
		Method:  "computer.workspace.list",
		Params: wire.Call{
			Context: &wire.Context{
				ProfileId:         "test",
				BackendGeneration: "generation",
			},
			Body: json.RawMessage(`{}`),
		},
	}
}

func connectorProofResponse(request wire.Request) wire.Response {
	return wire.Response{
		Jsonrpc: "2.0",
		Id:      &request.Id,
		Result: &wire.Outcome{
			Status:      "unknown",
			RequestId:   request.Id,
			Context:     *request.Params.Context,
			OperationId: request.Params.OperationId,
			Code:        testText("owner_outcome_unknown"),
		},
	}
}

func connectorProofFrames(t *testing.T, frames ...[]byte) []byte {
	t.Helper()
	var packet bytes.Buffer
	for _, frame := range frames {
		if err := ipc.WriteFrame(&packet, frame); err != nil {
			t.Fatal(err)
		}
	}
	return packet.Bytes()
}

func connectorProofJSON(t *testing.T, response wire.Response) []byte {
	t.Helper()
	frame, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestConnectorCloseProofExactCancellation(t *testing.T) {
	request := connectorProofRequest()
	frame := connectorProofJSON(t, connectorProofResponse(request))
	for _, end := range []error{io.EOF, syscall.ECONNRESET} {
		for _, buffered := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/frame=%v", end, buffered), func(t *testing.T) {
				var packet []byte
				if buffered {
					packet = connectorProofFrames(t, frame)
				}
				if err := connectorCloseProof(connectorProofReader{bytes.NewReader(packet), end}, &request); err != nil {
					t.Fatal("exact original cancellation and stream termination refused:", err)
				}
			})
		}
	}
	request.Params.OperationId = testText("original-operation")
	frame = connectorProofJSON(t, connectorProofResponse(request))
	if err := connectorCloseProof(bytes.NewReader(connectorProofFrames(t, frame)), &request); err != nil {
		t.Fatal("original operation identity refused:", err)
	}
}

// keptOutput keeps what is written after a cancellation closed the pipe.
type keptOutput struct {
	bytes.Buffer
}

func (*keptOutput) Close() error { return nil }

func TestConnectorCloseProofUsesCurrentCanceledOwnerResult(t *testing.T) {
	entered, returned := make(chan struct{}), make(chan struct{})
	s, err := server.New(server.Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{
			"computer.workspace.list": {Handle: func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
				close(entered)
				<-ctx.Done()
				close(returned)
				return nil, ctx.Err()
			}},
		},
	})
	if err != nil {
		t.Fatal("controlled owner fixture was not admitted", err)
	}
	client, input := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var output keptOutput
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, input, &output) }()
	request := connectorProofRequest()
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(1),
		"method":  "core.handshake",
		"params": map[string]any{"body": wire.Handshake{
			ProtocolMajor: wire.ProtocolMajor,
			ProtocolMinor: wire.ProtocolMinor,
			BuildId:       "build",
			ProfileId:     "test",
		}},
	})
	writeConnectorJSON(t, client, request)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("controlled owner did not enter")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("original canceled owner did not settle")
	}
	select {
	case <-returned:
	default:
		t.Fatal("the connection ended before its owner settled")
	}
	var greeting wire.Response
	readConnectorJSON(t, &output, &greeting)
	if greeting.Result == nil || greeting.Result.Status != "ok" {
		t.Fatal("handshake refused")
	}
	if err := connectorCloseProof(&output, &request); err != nil {
		t.Fatal("buffered current owner cancellation before EOF refused:", err)
	}
}

func TestConnectorCloseProofRejectsCrossedOrNonterminalFrames(t *testing.T) {
	request := connectorProofRequest()
	for _, test := range []struct {
		name   string
		change func(*wire.Response)
	}{
		{"envelope-id", func(r *wire.Response) { r.Id = testText("other") }},
		{"missing-envelope-id", func(r *wire.Response) { r.Id = nil }},
		{"request-id", func(r *wire.Response) { r.Result.RequestId = "other" }},
		{"profile", func(r *wire.Response) { r.Result.Context.ProfileId = "other" }},
		{"generation", func(r *wire.Response) { r.Result.Context.BackendGeneration = "other" }},
		{"unexpected-operation", func(r *wire.Response) { r.Result.OperationId = testText("other") }},
		{"status", func(r *wire.Response) { r.Result.Status = "ok" }},
		{"refused", func(r *wire.Response) { r.Result.Status = "refused" }},
		{"code", func(r *wire.Response) { r.Result.Code = testText("owner_output_invalid") }},
		{"missing-code", func(r *wire.Response) { r.Result.Code = nil }},
		{"data", func(r *wire.Response) { r.Result.Data = json.RawMessage(`{}`) }},
		{"null-data", func(r *wire.Response) { r.Result.Data = json.RawMessage(`null`) }},
		{"error-and-result", func(r *wire.Response) {
			r.Error = &wire.Fault{
				Code:    -32000,
				Message: "unexpected",
			}
		}},
		{"fault-only", func(r *wire.Response) {
			r.Result = nil
			r.Error = &wire.Fault{
				Code:    -32000,
				Message: "refused",
			}
		}},
		{"jsonrpc", func(r *wire.Response) { r.Jsonrpc = "1.0" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := connectorProofResponse(request)
			test.change(&response)
			if connectorCloseProof(bytes.NewReader(connectorProofFrames(t, connectorProofJSON(t, response))), &request) == nil {
				t.Fatal("crossed/nonterminal response accepted")
			}
		})
	}
	withOperation := request
	withOperation.Params.OperationId = testText("original-operation")
	for _, operation := range []*string{nil, testText("other-operation")} {
		response := connectorProofResponse(withOperation)
		response.Result.OperationId = operation
		if connectorCloseProof(bytes.NewReader(connectorProofFrames(t, connectorProofJSON(t, response))), &withOperation) == nil {
			t.Fatal("crossed/missing original operation accepted")
		}
	}
	valid := connectorProofJSON(t, connectorProofResponse(request))
	for _, malformed := range [][]byte{
		[]byte(`{`),
		[]byte(strings.Replace(string(valid), `"jsonrpc":"2.0"`, `"jsonrpc":"2.0","extra":true`, 1)),
		[]byte(strings.Replace(string(valid), `"requestId":"`+testCallID(2)+`"`, `"requestId":"other","requestId":"`+testCallID(2)+`"`, 1)),
		append(append([]byte{}, valid...), []byte(` {}`)...),
	} {
		if connectorCloseProof(bytes.NewReader(connectorProofFrames(t, malformed)), &request) == nil {
			t.Fatal("malformed, extra-key or ambiguous response accepted")
		}
	}
}

func TestConnectorCloseProofRequiresExactTermination(t *testing.T) {
	request := connectorProofRequest()
	valid := connectorProofJSON(t, connectorProofResponse(request))
	for _, packet := range [][]byte{
		connectorProofFrames(t, valid, valid),
		connectorProofFrames(t, valid, []byte(`{"jsonrpc":"2.0","id":"other","error":{"code":-32000,"message":"refused"}}`)),
		append(connectorProofFrames(t, valid), 0, 0),
		append(connectorProofFrames(t, valid), 0, 0, 0, 2, '{'),
		{0, 0},
		{0, 0, 0, 2, '{'},
		{0, 0, 0, 0},
	} {
		if connectorCloseProof(bytes.NewReader(packet), &request) == nil {
			t.Fatal("extra frame or incomplete stream accepted")
		}
	}
	for _, packet := range [][]byte{nil, connectorProofFrames(t, valid)} {
		if connectorCloseProof(connectorProofReader{bytes.NewReader(packet), os.ErrDeadlineExceeded}, &request) == nil {
			t.Fatal("timeout was misreported as stream termination")
		}
	}
}

func TestConnectorCloseProofKeepsRefusedStreamsStrict(t *testing.T) {
	request := connectorProofRequest()
	for _, end := range []error{io.EOF, syscall.ECONNRESET} {
		if err := connectorCloseProof(connectorProofReader{bytes.NewReader(nil), end}, nil); err != nil {
			t.Fatal("strict empty stream termination refused", err)
		}
	}
	for _, response := range []wire.Response{
		connectorProofResponse(request),
		{
			Jsonrpc: "2.0",
			Id:      &request.Id,
			Error: &wire.Fault{
				Code:    -32001,
				Message: "unauthenticated",
			},
		},
	} {
		if connectorCloseProof(bytes.NewReader(connectorProofFrames(t, connectorProofJSON(t, response))), nil) == nil {
			t.Fatal("unauthenticated/refused stream frame accepted")
		}
	}
}

func TestConnectorCloseProofRejectsPartialReset(t *testing.T) {
	request := connectorProofRequest()
	valid := connectorProofJSON(t, connectorProofResponse(request))
	for _, first := range []bool{false, true} {
		for _, partial := range [][]byte{{0, 0}, {0, 0, 0, 2, '{'}} {
			var packet []byte
			if first {
				packet = connectorProofFrames(t, valid)
			}
			packet = append(packet, partial...)
			if connectorCloseProof(connectorProofReader{bytes.NewReader(packet), syscall.ECONNRESET}, &request) == nil {
				t.Errorf("partial response followed by reset accepted (first=%v, partial=%v)", first, partial)
			}
		}
	}
}

// A connection has its own methods, and what ends it waits for every call it
// started, also for one whose peer is gone.
func TestAConnectionEndsOnlyAfterItsCallsReturned(t *testing.T) {
	client, host := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	binding := testBinding{
		BuildId:             "build",
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           "connector-runtime",
		ConnectorGeneration: "1",
	}
	entered, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	shared := map[string]envelope.Method{"computer.workspace.list": {
		Concurrent: true,
		Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
			close(entered)
			<-release
			return &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`{}`),
			}, nil
		},
	}}
	config := testConfig{
		Endpoint: testEndpoint{
			Binding:    binding,
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: shared,
		Sessions: func(given map[string]envelope.Method) (map[string]envelope.Method, func()) {
			methods := maps.Clone(given)
			methods["computer.member.observe"] = given["computer.workspace.list"]
			return methods, func() { close(ended) }
		},
	}
	done := make(chan error, 1)
	go func() { done <- serveConnection(context.Background(), host, config.listener()) }()
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	writeConnectorJSON(t, client, testHello{
		Binding: binding,
		Token:   config.Endpoint.Token,
	})
	var authenticated testBinding
	readConnectorJSON(t, client, &authenticated)
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(1),
		"method":  "core.handshake",
		"params": map[string]any{"body": wire.Handshake{
			ProtocolMajor: wire.ProtocolMajor,
			ProtocolMinor: wire.ProtocolMinor,
			BuildId:       "build",
			ProfileId:     "profile",
		}},
	})
	var reply wire.Response
	readConnectorJSON(t, client, &reply)
	var identity wire.Identity
	if reply.Result == nil || json.Unmarshal(reply.Result.Data, &identity) != nil || !slices.Contains(identity.Capabilities, "computer.member.observe") {
		t.Fatal("a connection does not offer its own methods")
	}
	if len(shared) != 1 {
		t.Fatal("a connection changed the shared methods")
	}
	writeConnectorJSON(t, client, map[string]any{
		"jsonrpc": "2.0",
		"id":      testCallID(2),
		"method":  "computer.workspace.list",
		"params": map[string]any{
			"context": wire.Context{
				ProfileId:         "profile",
				BackendGeneration: "backend",
			},
			"body": map[string]any{},
		},
	})
	<-entered
	_ = client.Close()
	select {
	case <-ended:
		t.Fatal("the connection ended under a call")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-ended
	<-done
}
