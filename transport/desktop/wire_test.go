package desktop

import (
	"math"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestValidateValue(t *testing.T) {
	if err := ValidateValue("ChatArchiveListRequest", wire.ChatArchiveListRequest{After: strings.Repeat("a", 64)}); err != nil {
		t.Fatal("valid value refused", err)
	}
	if err := ValidateValue("ChatArchiveListRequest", map[string]any{"after": 1}); err == nil {
		t.Fatal("wrong type admitted")
	}
	if err := ValidateValue("ChatArchiveListRequest", make(chan int)); err == nil {
		t.Fatal("unmarshalable value admitted")
	}
	if err := ValidateValue("NoSuchShape", "x"); err == nil {
		t.Fatal("unknown shape admitted")
	}
	if err := ValidateValue("decimal", "18446744073709551615"); err != nil {
		t.Fatal("decimal kind refused", err)
	}
}

// A handshake advertises what serve registers in one method[] list, so every
// declared method has to fit it at once.
func TestOneHandshakeHoldsEveryDeclaredMethod(t *testing.T) {
	if err := ValidateValue("method[]", append(wire.MethodNames(), "core.status")); err == nil {
		t.Fatal("a repeated method was admitted")
	}
	if err := ValidateValue("method[]", wire.MethodNames()); err != nil {
		t.Fatal(len(wire.MethodNames()), err)
	}
}

func TestDecimal(t *testing.T) {
	for want, v := range map[string]uint64{"0": 0, "7": 7, "18446744073709551615": math.MaxUint64} {
		if got := Decimal(v); got != want {
			t.Fatalf("Decimal(%d) = %q, want %q", v, got, want)
		}
		if err := ValidateValue("decimal", Decimal(v)); err != nil {
			t.Fatal("Decimal output is not a wire decimal", err)
		}
	}
}
