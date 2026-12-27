package connector

import (
	"fmt"
	"reflect"
	"testing"

	server "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
		if !reflect.DeepEqual(openedFromWire(value), server.OpenedFromWire(value)) {
			t.Fatal("opened differs")
		}
		domain := openedFromWire(value)
		if bindingToWire(domain.Endpoint.Binding) != value.Endpoint.Binding {
			t.Fatal("binding differs")
		}
	}
}
