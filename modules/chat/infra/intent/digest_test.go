package intent

import "testing"

func TestDigestIsLowercaseSHA256OfTheExactInput(t *testing.T) {
	for input, want := range map[string]string{
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	} {
		got, err := (SHA256{}).Digest([]byte(input))
		if err != nil || got != want {
			t.Fatalf("Digest(%q)=%q %v, want %q", input, got, err, want)
		}
	}
}
