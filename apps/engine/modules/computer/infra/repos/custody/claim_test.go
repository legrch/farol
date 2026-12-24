package custody

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

var challenge = strings.Repeat("a", 64)

func claims(t *testing.T) (*Claims, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "computer-authority")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenClaims(root)
	if err != nil {
		t.Fatal(err)
	}
	return store, filepath.Join(root, "app-verification-"+challenge+".json")
}

func TestAClaimIsMadeOnce(t *testing.T) {
	store, target := claims(t)
	if taken, err := store.Claimed(challenge); err != nil || taken {
		t.Fatal(err)
	}
	if err := store.Claim(challenge, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := store.Claim(challenge, []byte("two\n")); !errors.Is(err, repo.ClaimConsumed) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "one\n" || mode(t, target) != 0o600 {
		t.Fatal(err)
	}
	if taken, err := store.Claimed(challenge); err != nil || !taken {
		t.Fatal(err)
	}
}

func TestAClaimWhoseFolderWasNotSyncedStaysAndGrantsNothing(t *testing.T) {
	store, _ := claims(t)
	store.synced = func(string) error { return errors.New("not synced") }
	err := store.Claim(challenge, []byte("one\n"))
	if err == nil || errors.Is(err, repo.ClaimAbsent) || errors.Is(err, repo.ClaimConsumed) {
		t.Fatal("the partial claim is neither absent nor another's", err)
	}
	if taken, err := store.Claimed(challenge); err != nil || !taken {
		t.Fatal("it consumes the challenge", err)
	}
}

// A challenge is a digest; anything else names no file.
func TestAClaimOfNoDigestCreatesNothing(t *testing.T) {
	store, _ := claims(t)
	for _, name := range []string{"", "../bad", challenge + "/more"} {
		if _, err := store.Claimed(name); !errors.Is(err, errClaimChallenge) {
			t.Fatal(name, err)
		}
		if err := store.Claim(name, nil); !errors.Is(err, repo.ClaimAbsent) || !errors.Is(err, errClaimChallenge) {
			t.Fatal(name, err)
		}
	}
}

func TestAnUnsafeClaimFolderCreatesNothing(t *testing.T) {
	store, _ := claims(t)
	if err := os.Chmod(store.root, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claimed(challenge); !errors.Is(err, errClaimUnsafe) {
		t.Fatal(err)
	}
	if err := store.Claim(challenge, nil); !errors.Is(err, repo.ClaimAbsent) || !errors.Is(err, errClaimUnsafe) {
		t.Fatal(err)
	}
	missing, err := OpenClaims(filepath.Join(store.root, "absent"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := missing.Claimed(challenge); err == nil {
		t.Fatal("a missing folder answers nothing")
	}
	if err := missing.Claim(challenge, nil); !errors.Is(err, repo.ClaimAbsent) {
		t.Fatal(err)
	}
	if _, err := store.Claimed("../" + challenge); !errors.Is(err, errClaimChallenge) {
		t.Fatal(err)
	}
	if _, err := OpenClaims("relative"); !errors.Is(err, errClaimRoot) {
		t.Fatal(err)
	}
}
