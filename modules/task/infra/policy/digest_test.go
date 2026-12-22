package policy

import "testing"

func TestSHA256DigesterIsLowercaseSHA256(t *testing.T) {
	got, err := (SHA256Digester{}).Digest([]byte("abc"))
	if err != nil || got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("digest %q, %v", got, err)
	}
}
