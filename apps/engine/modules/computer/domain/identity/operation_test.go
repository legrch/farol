package identity_test

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/pkg/envelope"
)

func TestOperationIDMatchesEnvelope(t *testing.T) {
	cases := []string{"", strings.Repeat("a", 120), strings.Repeat("a", 121), "a b", "a\n", "é", "aé", "a\x00", "a\xff"}
	for _, c := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._:/-+@$" {
		cases = append(cases, string(c), "a"+string(c))
	}
	for _, v := range cases {
		if got, want := identity.OperationID(v), envelope.ValidID(v); got != want {
			t.Errorf("OperationID(%q) = %t, want %t", v, got, want)
		}
	}
}
