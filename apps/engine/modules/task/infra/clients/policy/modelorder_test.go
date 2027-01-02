package policy

import (
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

func TestModelOrderUsesObjectSourceOrder(t *testing.T) {
	raw := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"z","models":{"z":{"model":"m"},"a":{"model":"m"},"b":{"model":"m"}}}}}`)
	order, err := (JSONDecoder{}).ModelOrder(clientport.ModelOrderParams{
		ConfigJSON: raw,
		Harness:    "codex",
	})
	if err != nil || strings.Join(order, ",") != "z,a,b" {
		t.Fatalf("order %v, %v", order, err)
	}
	for _, bad := range [][]byte{nil, []byte(`null`), []byte(strings.Replace(string(raw), `"a":{"model":"m"}`, `"z":{"model":"m"}`, 1))} {
		if _, err := (JSONDecoder{}).ModelOrder(clientport.ModelOrderParams{
			ConfigJSON: bad,
			Harness:    "codex",
		}); err == nil {
			t.Fatal("accepted invalid config")
		}
	}
	if _, err := (JSONDecoder{}).ModelOrder(clientport.ModelOrderParams{
		ConfigJSON: raw,
		Harness:    "missing",
	}); err == nil {
		t.Fatal("accepted missing harness")
	}
}
