package document

import (
	"errors"
	"strings"
	"testing"
	"time"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// An amendment tells the publication that serves the document what was measured
// since, and nothing is withdrawn or published for it.
func TestAnAmendmentTellsTheServingPublication(t *testing.T) {
	d := newDocumented(t)
	saved, measured := kept(t, ""), &settings.Controls{ExecutableSHA256: "x"}
	if amended, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved,
		Measured: measured,
	}); err != nil || amended || len(d.facts) != 0 {
		t.Fatal("nothing is served", amended, err, len(d.facts))
	}
	if done, err := d.publish(t, saved, nil); !done || err != nil {
		t.Fatal(done, err)
	}
	before, claimed := d.Served(), len(d.claimed)
	d.at, d.fails = time.UnixMilli(2000), errors.New("lost")
	if amended, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved,
		Measured: measured,
	}); !errors.Is(err, d.fails) || amended {
		t.Fatal("a failed amendment", err)
	}
	d.fails = nil
	// Writes that moved nothing left it serving a later revision of the document.
	if amended, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved.With("revision", 5),
		Measured: measured,
	}); err != nil || !amended {
		t.Fatal("an amendment", amended, err)
	}
	last := d.facts[len(d.facts)-1]
	if *d.Served().Publication != *before.Publication || d.state(t).Revision != 1 || len(d.claimed) != claimed || len(d.updates) != 1 ||
		d.state(t).Known.Task.(*selection).name != "task 3" || last.NowMillis != 2000 || last.Controls != measured || !strings.HasPrefix(string(last.Snapshot), `{"status":"parsed"`) {
		t.Fatalf("told %+v", last)
	}
	if _, err := d.owner.Withdraw(); err != nil {
		t.Fatal(err)
	}
	if amended, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved,
		Measured: measured,
	}); err != nil || amended {
		t.Fatal("a publication that is gone", err)
	}
}
