package connector

import (
	"fmt"
	"reflect"
	"testing"

	server "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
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

// The member's mapping is the server's own, field for field.
func TestTheMappingIsTheServersOwn(t *testing.T) {
	var full wire.ComputerConnectorOpened
	next := 0
	fill(reflect.ValueOf(&full).Elem(), &next)
	without := full
	without.CodexRead, without.LaunchFile, without.LaunchSha256 = nil, nil, nil
	for _, value := range []wire.ComputerConnectorOpened{full, without} {
		if !reflect.DeepEqual(openedFromWire(value), mapping.OpenedFromWire(value)) {
			t.Fatal("opened differs")
		}
		if !reflect.DeepEqual(server.OpenedToWire(openedFromWire(value)), value) {
			t.Fatal("the server says another opened connector")
		}
		domain := openedFromWire(value)
		if bindingToWire(domain.Endpoint.Binding) != value.Endpoint.Binding {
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
