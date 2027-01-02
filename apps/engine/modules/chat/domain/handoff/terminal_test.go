package handoff

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestDigestAcceptsOnlyCanonicalNonzeroDigests(t *testing.T) {
	valid := strings.Repeat("ab", 31) + "01"
	digest, err := Digest(valid)
	if err != nil || digest[0] != 0xab || digest[31] != 0x01 {
		t.Fatalf("Digest(%q) = %x, %v", valid, digest, err)
	}
	for name, value := range map[string]string{
		"empty":   "",
		"zero":    strings.Repeat("0", 64),
		"upper":   strings.ToUpper(valid),
		"short":   valid[:62],
		"odd":     valid[:63],
		"long":    valid + "00",
		"non-hex": strings.Repeat("g", 64),
		"space":   " " + valid[1:],
	} {
		if d, err := Digest(value); err != domain.ErrHandoffInvalid || d != ([32]byte{}) && name != "zero" {
			t.Errorf("%s: Digest = %x, %v", name, d, err)
		}
	}
}

func TestExitCodeAcceptsOnlyCanonicalInt32(t *testing.T) {
	for value, want := range map[string]int{
		"0":           0,
		"1":           1,
		"-1":          -1,
		"2147483647":  2147483647,
		"-2147483648": -2147483648,
	} {
		if code, err := ExitCode(value); err != nil || code == nil || *code != want {
			t.Errorf("ExitCode(%q) = %v, %v", value, code, err)
		}
	}
	if code, err := ExitCode(""); code != nil || err != nil {
		t.Fatal("empty is no known code", code, err)
	}
	for _, value := range []string{"00", "-0", "01", "+1", "2147483648", "-2147483649", "x", " 1", "1 "} {
		if code, err := ExitCode(value); code != nil || err != domain.ErrHandoffInvalid {
			t.Errorf("ExitCode(%q) = %v, %v", value, code, err)
		}
	}
}
