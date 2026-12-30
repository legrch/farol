package connector

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
)

// fill gives every string of value its own text, so that a field that is
// dropped or crossed shows.
func fill(value reflect.Value, next *int) {
	switch value.Kind() {
	case reflect.String:
		*next++
		value.SetString(fmt.Sprint("v", *next))
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		fill(value.Elem(), next)
	case reflect.Struct:
		for i := range value.NumField() {
			fill(value.Field(i), next)
		}
	}
}

// The two ways of the mapping are each other's own, field for field.
func TestTheMappingGoesBothWays(t *testing.T) {
	var full wire.ComputerConnectorOpened
	next := 0
	fill(reflect.ValueOf(&full).Elem(), &next)
	without := full
	without.ShellRefusal = nil
	without.CodexRead, without.LaunchFile, without.LaunchSha256 = nil, nil, nil
	for _, value := range []wire.ComputerConnectorOpened{full, without} {
		if !reflect.DeepEqual(openedFromWire(value), mapping.OpenedFromWire(value)) {
			t.Fatal("opened differs")
		}
		if !reflect.DeepEqual(OpenedToWire(openedFromWire(value)), value) {
			t.Fatal("the way back says another opened connector")
		}
		opened := openedFromWire(value)
		if BindingToWire(opened.Endpoint.Binding) != value.Endpoint.Binding {
			t.Fatal("binding differs")
		}
	}
}

// A form of the wire is judged with its required and its unknown members.
func TestShapes(t *testing.T) {
	const request = `{"requestId":"00000000-0000-4000-8000-000000000001","workspaceId":"w","relativePath":"a.ts"}`
	for _, test := range []struct {
		name, raw string
		want      bool
	}{
		{"id", `"a"`, true}, {"id", `""`, false}, {"id", `1`, false}, {"NoSuchForm", `{}`, false}, {"id", `{`, false},
		{"TaskHandoffResultRequest", `{}`, false}, {"TaskHandoffResultRequest", request, false},
	} {
		if got := (Shapes{}).Valid(test.name, []byte(test.raw)); got != test.want {
			t.Errorf("%s %s: %v", test.name, test.raw, got)
		}
	}
}

// sessionBinding is a well-formed connector binding.
var sessionBinding = wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}

// codecOpened is a report the wire schema accepts.
func codecOpened() domain.Opened {
	return domain.Opened{
		Endpoint: domain.Endpoint{Binding: mapping.BindingFromWire(sessionBinding), SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)},
		Execution: connectorwire.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant",
			TurnID: "turn", Generation: "3"},
		AdmissionOperationID: "admission", Commands: "workspace",
	}
}

// The launch file is one line with these exact bytes; its digest is pinned by
// the host.
func TestCodecEncodesTheLaunchFileByteForByte(t *testing.T) {
	data, err := Codec{}.EncodeLaunch(codecOpened(), "/profile/lifecycle")
	want := `{"schema":"farol-go-connector/1","opened":{"endpoint":{"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend",` +
		`"runtimeId":"runtime","connectorGeneration":"9007199254740993"},"socketPath":"/private/tmp/fixture.sock","token":"` + strings.Repeat("a", 64) + `"},` +
		`"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"3"},` +
		`"admissionOperationId":"admission","commands":"workspace"},"lifecycleRoot":"/profile/lifecycle"}` + "\n"
	if err != nil || string(data) != want {
		t.Fatalf("%s %v", data, err)
	}
}

// Endpoints and reports are judged by the wire schema, the lifecycle root by
// the composed rule alone.
func TestCodecValidatesTheHostEdgeShapes(t *testing.T) {
	codec := Codec{LifecycleRoot: func(path string) bool { return path == "/profile" }}
	opened := codecOpened()
	if !codec.ValidOpened(opened) || !codec.ValidEndpoint(opened.Endpoint) || !codec.ValidLifecycleRoot("/profile") || codec.ValidLifecycleRoot("/other") {
		t.Fatal("a valid shape was refused, or the rule was not applied")
	}
	for _, level := range []authority.Commands{authority.NoCommands, authority.VerificationCommands, authority.WorkspaceCommands, authority.FullCommands} {
		opened.Commands = level
		if !codec.ValidOpened(opened) {
			t.Fatalf("a connection with commands %q was refused", level)
		}
	}
	if codec.ValidOpened(domain.Opened{}) || codec.ValidEndpoint(domain.Endpoint{}) {
		t.Fatal("an empty shape passed the schema")
	}
}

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
	roundTrip(t, "binding", mapping.BindingFromWire, BindingToWire)
	roundTrip(t, "endpoint", mapping.EndpointFromWire, endpointToWire)
	roundTrip(t, "execution", mapping.ExecutionFromWire, ExecutionToWire)
	roundTrip(t, "publication", mapping.PublicationFromWire, mapping.PublicationToWire)
	roundTrip(t, "codex read", codexReadFromWire, codexReadToWire)
	roundTrip(t, "opened", mapping.OpenedFromWire, OpenedToWire)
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
			domain := mapping.OpenedFromWire(original)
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
	if mapping.BindingFromWire(binding) != mapping.BindingFromWire(binding) || mapping.ExecutionFromWire(execution) != mapping.ExecutionFromWire(execution) || mapping.PublicationFromWire(publication) != mapping.PublicationFromWire(publication) {
		t.Fatal("equal wire values map to unequal domain values")
	}
	for i := range reflect.TypeFor[wire.ComputerConnectorBinding]().NumField() {
		other := binding
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == binding) != (mapping.BindingFromWire(other) == mapping.BindingFromWire(binding)) {
			t.Fatalf("binding field %d: equality differs between wire and domain", i)
		}
	}
	for i := range reflect.TypeFor[wire.ComputerConnectorExecution]().NumField() {
		other := execution
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == execution) != (mapping.ExecutionFromWire(other) == mapping.ExecutionFromWire(execution)) {
			t.Fatalf("execution field %d: equality differs between wire and domain", i)
		}
	}
	for i := range reflect.TypeFor[wire.ComputerAuthorityPublication]().NumField() {
		other := publication
		reflect.ValueOf(&other).Elem().Field(i).SetString("other")
		if (other == publication) != (mapping.PublicationFromWire(other) == mapping.PublicationFromWire(publication)) {
			t.Fatalf("publication field %d: equality differs between wire and domain", i)
		}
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

func TestSelectedReadIsReportedOnlyForASelection(t *testing.T) {
	if SelectedRead(nil) != nil {
		t.Fatal("a read without a selection")
	}
	selected := wire.TaskSelectedCodexReadSelection{Binding: wire.TaskBinding{Provider: "codex", HostId: "codex"}, Reference: wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}}
	if got := SelectedRead(&selected); got == nil || *got != codexReadFromWire(selected) {
		t.Fatal("selection", got)
	}
}
