package intent

import "testing"

func TestFingerprintIsStableLowercaseSHA256Hex(t *testing.T) {
	// Known SHA-256 vectors pin the persisted-intention digest format.
	for in, want := range map[string]string{
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	} {
		if got := Fingerprint([]byte(in)); got != want {
			t.Fatalf("Fingerprint(%q) = %s", in, got)
		}
	}
	if Fingerprint(nil) != Fingerprint([]byte{}) || Fingerprint([]byte("a")) == Fingerprint([]byte("b")) {
		t.Fatal("fingerprint is not a pure function of the bytes")
	}
}
