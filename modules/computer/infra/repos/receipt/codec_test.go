//go:build darwin || linux

package receipt

import (
	"strings"
	"testing"

	domain "github.com/legrch/farol/modules/computer/domain/receipt"
)

func text() string {
	sha := strings.Repeat("a", 64)
	return `{"ownerId":"o","sessionId":"s","taskId":"t","taskEpoch":7.0,"participantId":"p","turnId":"u","generation":7,` +
		`"schema":1,"challengeSha256":"` + sha + `","callIdSha256":"` + sha + `","workspaceId":"w","operation":"workspace.list",` +
		`"entryCount":2,"truncated":true,"recordedAt":"2026-12-01T10:00:00.000Z"}`
}

func TestDecodeIsStrict(t *testing.T) {
	value, ok := decode([]byte(text()))
	if !ok || value.TaskEpoch != 7 || !value.Truncated || value.EntryCount != 2 {
		t.Fatal(value, ok)
	}
	for name, spoiled := range map[string]string{
		"not json":     text()[:20],
		"not object":   "[]",
		"other case":   strings.Replace(text(), "ownerId", "OwnerId", 1),
		"extra":        strings.Replace(text(), "{", `{"x":1,`, 1),
		"text number":  strings.Replace(text(), `:7,"schema"`, `:"7","schema"`, 1),
		"fraction":     strings.Replace(text(), `:7,"schema"`, `:7.5,"schema"`, 1),
		"unsafe":       strings.Replace(text(), `:7,"schema"`, `:9007199254740992,"schema"`, 1),
		"not boolean":  strings.Replace(text(), "true", "1", 1),
		"not a string": strings.Replace(text(), `"o"`, "1", 1),
		"trailing":     text() + "{}",
	} {
		if _, ok := decode([]byte(spoiled)); ok {
			t.Error(name)
		}
	}
}

// The two sums are what Node answers for the same JSON.stringify inputs.
func TestSealDigestsWhatTheTypeScriptDigests(t *testing.T) {
	repo, _ := fixture(t)
	prior, ok := decode([]byte(text()))
	if !ok {
		t.Fatal("fixture")
	}
	proof := domain.Proof{ParentOperationID: "p", EffectID: "e", RootDevice: "1", RootInode: "2", Readback: "verified-absent"}
	none, err := repo.Seal(proof, nil)
	if err != nil || none.PriorReceiptDigest != "" || none.Digest != withoutPrior {
		t.Fatal(none, err)
	}
	with, err := repo.Seal(proof, &prior)
	if err != nil || with.PriorReceiptDigest != priorSum || with.Digest != withPrior {
		t.Fatal(with, err)
	}
}

const (
	priorSum     = "001432d5a4a2305daab8f09c1284470477828d2de6c927978b519dbff3d23dfe"
	withPrior    = "24b86d03984438b2a3fe75512b3341a87aaee9c99926a06b12b0ad4c88d8ebc4"
	withoutPrior = "30cb61b5f63d85926361d427fbef1708d0fa4575366277de2a34ca90ef8ccf37"
)
