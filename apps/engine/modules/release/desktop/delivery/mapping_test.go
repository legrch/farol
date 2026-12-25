package delivery

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOnlyAnUpdateRootIsWorkedIn(t *testing.T) {
	for path, want := range map[string]bool{
		root: true, "/installed-updates": true, "installed-updates": false, root + "/": false, root + "/x": false, "": false,
	} {
		if rooted(path) != want {
			t.Errorf("%q: %v", path, !want)
		}
	}
}

func TestAStateIsOneOfTheWire(t *testing.T) {
	for want, w := range map[string]*work{
		`{"state":"running"}`: {},
		`{"state":"running","stage":"transferring","receivedBytes":"0"}`: {stage: transferring},
		`{"state":"done","result":{}}`:                                   {over: true, result: json.RawMessage(`{}`)},
		`{"state":"failed","code":"UPDATE_DISK_FULL","unknown":false}`:   {over: true, failure: delivery.Refuse(delivery.NoRoom)},
	} {
		got, err := json.Marshal(stateOf(w))
		if err != nil || string(got) != want || wire.Validate("ReleaseDeliveryState", got) != nil {
			t.Errorf("%s, %v, want %s", got, err, want)
		}
	}
}

func TestACleanupWithoutARootNamesNone(t *testing.T) {
	got := cleanedOf(lease.Report{Unscanned: []string{root}, Absent: true})
	if got.Complete || got.Incomplete || got.Device != nil || got.Inode != nil {
		t.Errorf("%+v", got)
	}
}
