//go:build darwin || linux

package delivery

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestAReadyUpdateIsRecordedAsTheDesktopReadsIt(t *testing.T) {
	root, r := updateRoot(t), New()
	if r.Offered(root) {
		t.Fatal("an update is offered")
	}
	manifest := selection.Manifest{Version: "1.0.0", ArchiveSize: 7}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for notes, field := range map[string]string{"": "", "A <b> & more": `"notes":"A <b> & more",`} {
		record, err := r.Offer(root, delivery.Ready{Handle: "/h", ID: id, Manifest: manifest, Notes: notes})
		if err != nil || record != digestOf([]byte(content(t, root, readyFile))) {
			t.Fatal(record, err)
		}
		want := `{"schema":"farol.ready-update/1","handle":"/h","manifest":` + string(raw) + `,` + field + `"operation":null,"downloadId":"` + id + `"}` + "\n"
		if got := content(t, root, readyFile); got != want || !r.Offered(root) {
			t.Errorf("record = %s, want %s", got, want)
		}
	}
	if _, err := r.Offer(root, delivery.Ready{Handle: "/h", ID: "short", Manifest: manifest}); err == nil {
		t.Error("a record that no reader takes was written")
	}
}

func TestAnUpdateMayBeOfferedWhereNothingCanBeRead(t *testing.T) {
	if !New().Offered("/none/installed-updates") {
		t.Error("nobody looked, and the update is said to be not offered")
	}
}
