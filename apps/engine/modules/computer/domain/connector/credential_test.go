package connector

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRecordCredentialAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "recordCredential", func(settings Settings, input struct {
		Credential Credential `json:"credential"`
	}) (Delta, error) {
		return RecordCredential(settings, input.Credential)
	})
}

func TestCredentialFenceAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "beginCredential", func(settings Settings, _ none) (Delta, error) {
		return BeginCredential(settings)
	})
	replay(t, "completeCredential", func(settings Settings, input struct {
		TunnelID   string  `json:"tunnelId"`
		Generation uint64  `json:"generation"`
		Revision   *uint64 `json:"revision"`
	}) (Delta, error) {
		return CompleteCredential(settings, input.TunnelID, input.Generation, input.Revision)
	})
	replay(t, "releaseCredential", func(settings Settings, input struct {
		Generation uint64 `json:"generation"`
		Revision   uint64 `json:"revision"`
	}) (Delta, error) {
		return ReleaseCredential(settings, input.Generation, input.Revision)
	})
}

func TestASecretNeverPrintsItsValue(t *testing.T) {
	const value = "fixture-runtime-key-0123456789"
	secret := NewSecret(value)
	type outer struct {
		Exported Secret
		hidden   Secret
		pointer  *Secret
	}
	held := outer{Exported: secret, hidden: secret, pointer: &secret}
	encoded, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	for _, printed := range []string{
		secret.String(), string(encoded),
		fmt.Sprintf("%v %s %+v %#v %q %x %d", secret, secret, secret, secret, secret, secret, secret),
		fmt.Sprintf("%v %+v %#v", held, held, held),
		fmt.Sprint(&held, []Secret{secret}, map[string]Secret{"key": secret}),
		fmt.Errorf("store: %w", errors.New(secret.String())).Error(),
	} {
		if strings.Contains(printed, "fixture-runtime") || strings.Contains(printed, hex.EncodeToString([]byte("fixture-runtime"))) {
			t.Fatal("the key was printed")
		}
	}
	if secret.Reveal() != value {
		t.Fatal("the value is lost")
	}
}

func TestSecretAndTunnelBounds(t *testing.T) {
	long := strings.Repeat("k", 512)
	for value, want := range map[string]bool{
		strings.Repeat("k", 20): true, long: true, long + "k": false, strings.Repeat("k", 19): false,
		strings.Repeat("k", 19) + " ": false, strings.Repeat("k", 19) + "\x7f": false, strings.Repeat("k", 19) + "é": false,
		strings.Repeat("!", 10) + strings.Repeat("~", 10): true,
	} {
		if NewSecret(value).Valid() != want {
			t.Errorf("a key of %d characters: want %v", len(value), want)
		}
	}
	if NewSecret("abc").Digest() != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error("the digest is a SHA-256 in hexadecimal")
	}
	for value, want := range map[string]bool{"tunnel_fixture:1.a-B": true, "": false, "a b": false, "a/b": false, strings.Repeat("t", 161): false} {
		if ValidTunnelID(value) != want {
			t.Errorf("tunnel %q: want %v", value, want)
		}
	}
}
