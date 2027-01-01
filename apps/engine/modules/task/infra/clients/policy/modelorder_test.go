package policy

import (
	"strings"
	"testing"
)

func TestModelOrderUsesObjectSourceOrder(t *testing.T) {
	raw := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"z","models":{"z":{"model":"m"},"a":{"model":"m"},"b":{"model":"m"}}}}}`)
	order, err := (JSONDecoder{}).ModelOrder(raw, "codex")
	if err != nil || strings.Join(order, ",") != "z,a,b" {
		t.Fatalf("order %v, %v", order, err)
	}
	for _, bad := range [][]byte{nil, []byte(`null`), []byte(strings.Replace(string(raw), `"a":{"model":"m"}`, `"z":{"model":"m"}`, 1))} {
		if _, err := (JSONDecoder{}).ModelOrder(bad, "codex"); err == nil {
			t.Fatal("accepted invalid config")
		}
	}
	if _, err := (JSONDecoder{}).ModelOrder(raw, "missing"); err == nil {
		t.Fatal("accepted missing harness")
	}
}
