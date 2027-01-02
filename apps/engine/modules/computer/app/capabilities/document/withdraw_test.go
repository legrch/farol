package document

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestDocumentsPublishTheSavedApproval(t *testing.T) {
	d := newDocumented(t)
	if d.Served() != (settings.Served{Kind: settings.ServedNone}) {
		t.Fatal("something is served before a publication")
	}
	// What was measured travels as it is given, and nothing where nothing is.
	serve := func(saved *document.Object, measured *proof.Controls) settings.Served {
		t.Helper()
		acknowledged, err := d.publish(t, saved, measured)
		if err != nil || acknowledged != (d.Served().Publication != nil) {
			t.Fatal(acknowledged, err)
		}
		return d.Served()
	}
	got := serve(kept(t, ""), nil)
	if got.Kind != settings.ServedEmpty || got.Publication.Fence != "1" || got.Publication.StoreRevision != "8" || got.Publication.SettingsRevision != "1" ||
		got.Publication.PublishOperationID != "operation-2" || strings.Join(d.claimed, " ") != "operation-1 operation-2" {
		t.Fatalf("an empty selection: %+v %v", got.Publication, d.claimed)
	}
	if known := d.state(t).Known; !known.Renewable || known.Publication != *got.Publication || known.Task.(*selection).name != "task 1" {
		t.Fatalf("the record: %+v", known)
	}
	if said := d.facts[0]; said.NowMillis != 1000 || !strings.HasPrefix(string(said.Snapshot), `{"status":"parsed"`) || said.Controls != nil {
		t.Fatalf("said: %+v", said)
	}
	// Folders without a verified identity are not an empty selection.
	if got := serve(kept(t, unbound), nil); got.Kind != settings.ServedNone || len(d.facts) != 1 || len(d.updates) != 1 {
		t.Fatalf("unbound folders: %+v %d", got, len(d.facts))
	}
	measured := &proof.Controls{
		ExecutableSHA256: "x",
		MessageLacking:   true,
		Interrupt: &proof.Control{
			Kind:             "k",
			Protocol:         "p",
			BaseSchemaSHA256: "b",
			SchemaSHA256:     "s",
		},
	}
	// The publication is over exactly the receipt of its own withdrawal.
	if got := serve(kept(t, bound), measured); got.Kind != settings.ServedGranted || got.Publication.Fence != "3" || got.Publication.StoreRevision != "9" ||
		len(d.approvals[1].Workspaces) != 1 || d.approvals[1].ComputerID != documentComputer || !d.facts[1].Controls.Same(measured) {
		t.Fatalf("a verified folder: %+v", got.Publication)
	}
	for i, kind := range d.served {
		if kind != settings.ServedNone {
			t.Fatal("served before the acknowledgement", i, kind)
		}
	}

	// A longer list than an approval holds is published to nobody.
	first := kept(t, bound).List("computer.workspaces")[0].(*document.Object)
	folders := []any{}
	for i := range authority.ApprovedWorkspaces + 1 {
		folders = append(folders, first.With("workspaceId", fmt.Sprintf("00000000-0000-4000-8000-%012d", i+10)).With("root", fmt.Sprint("/a", i)))
	}
	if got := serve(kept(t, bound).With("computer.workspaces", folders), nil); got.Kind != settings.ServedNone || len(d.facts) != 2 {
		t.Fatalf("a longer list: %+v %d", got, len(d.facts))
	}
	// So is a document with more excluded paths in all than an approval holds.
	excluded := []any{}
	for i := range authority.ApprovedExclusions + 1 {
		excluded = append(excluded, fmt.Sprintf("/a/p%d", i))
	}
	longer := kept(t, bound).With("computer.workspaces", []any{first.With("excludedPaths", excluded)})
	if got := serve(longer, nil); got.Kind != settings.ServedNone || len(d.facts) != 2 || len(d.updates) != 2 {
		t.Fatalf("more excluded paths: %+v %d", got, len(d.facts))
	}
}

// A withdrawal lets the admission under way finish: while the effects gate is
// held, the fence stays where that admission started.
func TestAWithdrawalWaitsForTheAdmissionUnderWay(t *testing.T) {
	d := newDocumented(t)
	d.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := d.Withdraw(t.Context())
		done <- err
	}()
	select {
	case err := <-done:
		t.Error("withdrawn while the gate was held", err)
		done <- err
	case <-time.After(100 * time.Millisecond):
	}
	crossed := !d.owner.Inactive(0) && d.owner.Inactive(1)
	d.effects.Unlock()
	if err := <-done; err != nil || crossed || !d.owner.Inactive(1) {
		t.Fatal("withdrawn across the admission", err, crossed)
	}
}

// Nothing is served from the moment a withdrawal begins, however it ends.
func TestDocumentsServeNothingFromTheWithdrawal(t *testing.T) {
	for name, lose := range map[string]func(*documented) error{
		"identifier": func(d *documented) error { d.noID = errors.New("no identifier"); return d.noID },
		"claim":      func(d *documented) error { d.refuse = errUnavailable; return d.refuse },
		"status":     func(d *documented) error { d.statusErr = errStatus; return errStatus },
	} {
		d := newDocumented(t)
		if done, err := d.publish(t, kept(t, bound), nil); !done || err != nil {
			t.Fatal(done, err)
		}
		during := ""
		d.afterClaim = func() { during = d.Served().Kind }
		want := lose(d)
		if publisher, err := d.Withdraw(t.Context()); publisher != nil || !errors.Is(err, want) || d.Served().Kind != settings.ServedNone || during == settings.ServedGranted {
			t.Fatal(name, publisher, err, d.Served().Kind, during)
		}
	}
}

// A refused publication serves nothing and says why. The approval of another
// owner or Computer is refused before the owner of the tasks is asked.
func TestDocumentsRefuseAPublication(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*documented)
		want   string
		asked  int
	}{
		"another computer": {func(d *documented) { d.identity.ComputerID = "other" }, "COMPUTER_APPROVAL_INPUT_INVALID", 0},
		"another owner":    {func(d *documented) { d.identity.OwnerID = "other" }, "COMPUTER_APPROVAL_INPUT_INVALID", 0},
		"task refusal":     {func(d *documented) { d.fails = errors.New("refused") }, "refused", 1},
		"identifier":       {func(d *documented) { d.noID = errors.New("no identifier") }, "no identifier", 0},
	} {
		d := newDocumented(t)
		publisher, err := d.Withdraw(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tc.change(d)
		done, err := publisher.Publish(t.Context(), peerport.PublishParams{
			Saved:    kept(t, bound),
			Measured: nil,
		})
		if done || err == nil || err.Error() != tc.want || len(d.facts) != tc.asked || len(d.updates) != 0 || len(d.claimed) != 1 || d.Served().Publication != nil {
			t.Fatal(name, done, err, len(d.facts), d.claimed)
		}
	}
	if publication.Unknown().Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal(publication.Unknown())
	}
}
