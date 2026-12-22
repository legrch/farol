package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

func TestPendingMatchesOnlyTheExactCanonicalIntent(t *testing.T) {
	original := store.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2}, OwnerID: "owner", Interrupted: &store.InterruptedRecovery{OriginalHandoffID: "h"}}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	in := store.PreparedEmptyInput{Original: original, PendingSHA: sha256.Sum256(raw)}
	if !PendingMatches(raw, in) {
		t.Fatal("exact intent refused")
	}
	for name, changed := range map[string][]byte{
		"alias":     bytes.Replace(raw, []byte(`"OwnerID"`), []byte(`"ownerID"`), 1),
		"spaced":    bytes.Replace(raw, []byte(`,`), []byte(`, `), 1),
		"trailing":  append(append([]byte(nil), raw...), []byte(" {}")...),
		"unknown":   bytes.Replace(raw, []byte(`{"Profile"`), []byte(`{"Other":1,"Profile"`), 1),
		"other":     bytes.Replace(raw, []byte(`"owner"`), []byte(`"other"`), 1),
		"too short": []byte("{"),
	} {
		selected := in
		selected.PendingSHA = sha256.Sum256(changed)
		if PendingMatches(changed, selected) {
			t.Errorf("%s: accepted", name)
		}
	}
	other := in
	other.PendingSHA[0]++
	if PendingMatches(raw, other) {
		t.Fatal("another digest accepted")
	}
}
