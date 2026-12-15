package connector

import (
	"reflect"
	"strconv"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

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
		t.Fatalf("%s: wire to domain to wire changed the value:\n got %+v\nwant %+v", name, got, original)
	}
	domain := filled[D]()
	if got := from(to(domain)); !reflect.DeepEqual(got, domain) {
		t.Fatalf("%s: domain to wire to domain changed the value:\n got %+v\nwant %+v", name, got, domain)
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
				t.Fatalf("wire to domain changed which optional fields are present: %+v", domain)
			}
			back := OpenedToWire(domain)
			if !reflect.DeepEqual(back, original) {
				t.Fatalf("round trip changed the value:\n got %+v\nwant %+v", back, original)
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

func TestListenerClosesAFailedStartLikeTheListener(t *testing.T) {
	if err := NewListener(nil).Close(t.Context()); err == nil {
		t.Fatal("closing the endpoint of a failed start must report unavailable, as the bare listener did")
	}
}
