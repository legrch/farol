package delivery

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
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

func TestASettlementSaysOnlyWhatItHas(t *testing.T) {
	for want, settled := range map[string]*owner.SettleResult{
		`{"outcome":"idle"}`: {Outcome: owner.Idle},
		`{"outcome":"settled","phase":"rolled_back","declinedBuildId":"` + digest + `"}`: {Outcome: owner.Ended, Phase: "rolled_back", Declined: digest},
		`{"outcome":"ready","handle":"/h","downloadId":"cccccccccccccccccccccccccccccccc","record":"` + digest + `","manifest":{"a":1},"blockedBy":"UPDATE_HELPER_NOT_STARTED"}`: {
			Outcome: owner.Offered, Handle: "/h", ID: "cccccccccccccccccccccccccccccccc", Record: digest, Manifest: []byte(`{"a":1}`), BlockedBy: "UPDATE_HELPER_NOT_STARTED",
		},
	} {
		got, err := json.Marshal(settledOf(settled))
		if err != nil || string(got) != want || wire.Validate("ReleaseDeliverySettled", got) != nil {
			t.Errorf("%s, %v, want %s", got, err, want)
		}
	}
}

func TestWhatASweepKeptIsCutToTheWire(t *testing.T) {
	swept := &sweep.NextResult{More: true, Kept: slices.Repeat([]string{strings.Repeat("é", keptBytes)}, keptLines+1)}
	got := sweptOf(swept)
	data, err := json.Marshal(got)
	if err != nil || wire.Validate("ReleaseDeliverySwept", data) != nil || len(got.Kept) != keptLines || len(got.Kept[0]) != keptBytes || !got.More {
		t.Error(err, len(got.Kept), len(got.Kept[0]))
	}
	if got := sweptOf(&sweep.NextResult{Kept: []string{"a\r\x00" + strings.Repeat("é", keptBytes)}}).Kept[0]; !utf8.ValidString(got) || strings.ContainsAny(got, "\r\x00") {
		t.Errorf("%q", got)
	}
}
