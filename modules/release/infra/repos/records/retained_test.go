package records

import (
	"encoding/json"
	"testing"
)

func TestOpaqueManifestAndLosslessInode(t *testing.T) {
	raw := []byte(`{"schema":"farol.ready-update/1","handle":"fixture","manifest": { "unknown": [1, null] },"operation":null}`)
	r, err := DecodeRetained(raw)
	if err != nil || string(r.Manifest) != `{ "unknown": [1, null] }` || r.Operation != nil {
		t.Fatalf("opaque manifest changed: %+v, %v", r, err)
	}
	for i := range raw {
		raw[i] = 'x'
	}
	if string(r.Manifest) != `{ "unknown": [1, null] }` {
		t.Fatal("manifest aliased caller buffer")
	}
	v := map[string]any{"schema": "farol.rejected-update-target/1", "operationId": acceptedOperation().ID, "source": acceptedOperation().Source, "target": acceptedOperation().Target, "directoryIdentity": map[string]string{"device": "18446744073709551615", "inode": "123456789012345678901234567890"}}
	data, _ := json.Marshal(v)
	witness, err := DecodeRejectedTarget(data, acceptedOperation())
	if err != nil || witness.Inode != "123456789012345678901234567890" || witness.Device != "18446744073709551615" {
		t.Fatalf("native identity was numerically coerced: %+v, %v", witness, err)
	}
}
