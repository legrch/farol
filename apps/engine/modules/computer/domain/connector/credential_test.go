package connector

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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
	held := outer{
		Exported: secret,
		hidden:   secret,
		pointer:  &secret,
	}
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
		strings.Repeat("k", 20):          true,
		long:                             true,
		long + "k":                       false,
		strings.Repeat("k", 19):          false,
		strings.Repeat("k", 19) + " ":    false,
		strings.Repeat("k", 19) + "\x7f": false,
		strings.Repeat("k", 19) + "é":    false,
		strings.Repeat("!", 10) + strings.Repeat("~", 10): true,
	} {
		if NewSecret(value).Valid() != want {
			t.Errorf("a key of %d characters: want %v", len(value), want)
		}
	}
	if NewSecret("abc").Digest() != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error("the digest is a SHA-256 in hexadecimal")
	}
	for value, want := range map[string]bool{
		"tunnel_fixture:1.a-B":   true,
		"":                       false,
		"a b":                    false,
		"a/b":                    false,
		strings.Repeat("t", 161): false,
	} {
		if ValidTunnelID(value) != want {
			t.Errorf("tunnel %q: want %v", value, want)
		}
	}
}

func TestSelectClientAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectClient", func(settings Settings, input selectionRow) (Delta, error) {
		return SelectClient(settings, ClientSelection(input), recordNow)
	})
}

func TestSelectTunnelAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectTunnel", func(settings Settings, input struct {
		TunnelID string `json:"tunnelId"`
	}) (Delta, error) {
		return SelectTunnel(settings, input.TunnelID)
	})
}

func TestAnotherClientIsRefusedOverAnUnknownOutcomeAndUnderARunningOne(t *testing.T) {
	fenced := func(t *testing.T) Settings { return wrote(t, fresh())(BeginCredential(fresh())) }
	lost := func(t *testing.T) Settings { return observed(t, fresh(), RuntimeUnknown) }
	for name, row := range map[string]struct {
		settings func(*testing.T) Settings
		running  bool
		want     error
	}{
		"nothing is open":                      {func(*testing.T) Settings { return fresh() }, false, nil},
		"a client runs":                        {func(*testing.T) Settings { return fresh() }, true, domain.ErrConnectorStop},
		"a key change of unknown outcome":      {fenced, false, domain.ErrConnectorUnknown},
		"a start of unknown outcome":           {lost, false, domain.ErrConnectorUnknown},
		"the unknown comes before the running": {lost, true, domain.ErrConnectorUnknown},
	} {
		settings := row.settings(t)
		if got := AdmitClient(settings, row.running); got != row.want {
			t.Errorf("%s: %v, want %v", name, got, row.want)
		}
		if _, err := SelectClient(settings, ClientSelection{Version: "2"}, recordNow); (err == nil) != (row.want != error(domain.ErrConnectorUnknown)) {
			t.Errorf("%s: the record says %v", name, err)
		}
	}
}

// None but the owner of the key ends an unknown key change.
func TestNoRuleHidesAnUnknownKeyChange(t *testing.T) {
	fenced := wrote(t, fresh())(BeginCredential(fresh()))
	owners := map[string]bool{
		"Apply":              true,
		"CompleteCredential": true,
		"ReleaseCredential":  true,
	}
	for name, calls := range writers {
		if owners[name] {
			continue
		}
		for _, call := range calls(fenced) {
			if delta, err := call(); err == nil && !merged(t, fenced, delta).Uncertain() {
				t.Errorf("%s hides an unknown key change", name)
			}
		}
	}
}
