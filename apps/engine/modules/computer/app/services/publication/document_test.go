package publication

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const documentComputer = "00000000-0000-4000-8000-000000000001"

func kept(t *testing.T, folder string) *document.Object {
	t.Helper()
	first, err := document.Default(documentComputer)
	if err != nil {
		t.Fatal(err)
	}
	if folder == "" {
		return first
	}
	value, err := document.Decode([]byte(folder))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := document.Parse(first.With("computer.workspaces", []any{value}))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

const unbound = `{"workspaceId":"00000000-0000-4000-8000-000000000002","root":"/a","label":"A","access":"read","excludedPaths":[]}`

var bound = strings.Replace(unbound, `"excludedPaths":[]`, `"excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"}`, 1)

// documented is a harness whose Store confirms each approval, and the owner of
// the tasks that its publications ask.
type documented struct {
	*harness
	*Documents
	at        time.Time
	facts     []*peer.DocumentFacts
	approvals []authority.Approval
	served    []string
	fails     error
	noID      error
}

func (d *documented) Carry(_ context.Context, facts *peer.DocumentFacts, approval authority.Approval) (any, error) {
	d.facts, d.approvals = append(d.facts, facts), append(d.approvals, approval)
	d.served = append(d.served, d.Served().Kind)
	if d.fails != nil {
		return nil, d.fails
	}
	return &selection{name: fmt.Sprint("task ", len(d.facts))}, nil
}

func (d *documented) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	d.status = repo.ApprovalStatus{Revision: revision + 1, Generation: a.Generation, ApprovalPresent: true}
	return d.harness.UpdateApproval(ctx, revision, a)
}

func newDocumented(t *testing.T) *documented {
	t.Helper()
	d := &documented{harness: newHarness(t), at: time.UnixMilli(1000)}
	d.identity = authority.PublicationIdentity{OwnerID: "owner-desktop", ComputerID: documentComputer}
	parts := d.dependencies()
	parts.Store = d
	root, err := New(parts)
	if err != nil {
		t.Fatal(err)
	}
	d.svc = root
	operations := 0
	d.Documents = NewDocuments(DocumentDependencies{Root: root, Gate: &sync.Mutex{}, Tasks: d, Now: func() time.Time { return d.at },
		NewID: func() (string, error) { operations++; return fmt.Sprint("operation-", operations), d.noID }})
	return d
}

func (d *documented) publish(t *testing.T, saved *document.Object, measured *settings.Controls) (bool, error) {
	t.Helper()
	publisher, err := d.Withdraw(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if d.Served().Kind != settings.ServedNone || d.svc.activation.Active {
		t.Fatal("a withdrawn approval is still served")
	}
	return publisher.Publish(t.Context(), saved, measured)
}

func TestDocumentsPublishTheSavedApproval(t *testing.T) {
	d := newDocumented(t)
	if d.Served() != (settings.Served{Kind: settings.ServedNone}) {
		t.Fatal("something is served before a publication")
	}
	// What was measured travels as it is given, and nothing where nothing is.
	serve := func(saved *document.Object, measured *settings.Controls) settings.Served {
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
	if known := d.svc.known; !known.Renewable || known.Publication != *got.Publication || known.Task.(*selection).name != "task 1" {
		t.Fatalf("the record: %+v", known)
	}
	if said := d.facts[0]; said.NowMillis != 1000 || !strings.HasPrefix(string(said.Snapshot), `{"status":"parsed"`) || said.Controls != nil {
		t.Fatalf("said: %+v", said)
	}
	// Folders without a verified identity are not an empty selection.
	if got := serve(kept(t, unbound), nil); got.Kind != settings.ServedNone || len(d.facts) != 1 || len(d.updates) != 1 {
		t.Fatalf("unbound folders: %+v %d", got, len(d.facts))
	}
	measured := &settings.Controls{ExecutableSHA256: "x", MessageLacking: true, Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}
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
		done, err := publisher.Publish(t.Context(), kept(t, bound), nil)
		if done || err == nil || err.Error() != tc.want || len(d.facts) != tc.asked || len(d.updates) != 0 || len(d.claimed) != 1 || d.Served().Publication != nil {
			t.Fatal(name, done, err, len(d.facts), d.claimed)
		}
	}
	if rules.Unknown().Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal(rules.Unknown())
	}
}

// An amendment tells the publication that serves the document what was measured
// since, and nothing is withdrawn or published for it.
func TestAnAmendmentTellsTheServingPublication(t *testing.T) {
	d := newDocumented(t)
	saved, measured := kept(t, ""), &settings.Controls{ExecutableSHA256: "x"}
	if amended, err := d.Amend(t.Context(), saved, measured); err != nil || amended || len(d.facts) != 0 {
		t.Fatal("nothing is served", amended, err, len(d.facts))
	}
	if done, err := d.publish(t, saved, nil); !done || err != nil {
		t.Fatal(done, err)
	}
	before, claimed := d.Served(), len(d.claimed)
	d.at, d.fails = time.UnixMilli(2000), errors.New("lost")
	if amended, err := d.Amend(t.Context(), saved, measured); !errors.Is(err, d.fails) || amended {
		t.Fatal("a failed amendment", err)
	}
	d.fails = nil
	// Writes that moved nothing left it serving a later revision of the document.
	if amended, err := d.Amend(t.Context(), saved.With("revision", 5), measured); err != nil || !amended {
		t.Fatal("an amendment", amended, err)
	}
	last := d.facts[len(d.facts)-1]
	if *d.Served().Publication != *before.Publication || d.svc.activation.Revision != 1 || len(d.claimed) != claimed || len(d.updates) != 1 ||
		d.svc.known.Task.(*selection).name != "task 3" || last.NowMillis != 2000 || last.Controls != measured || !strings.HasPrefix(string(last.Snapshot), `{"status":"parsed"`) {
		t.Fatalf("told %+v", last)
	}
	d.svc.known = nil
	if amended, err := d.Amend(t.Context(), saved, measured); err != nil || amended {
		t.Fatal("a publication that is gone", err)
	}
}

// Holding asks nothing of the protected store: none is shown served and the
// root's fence is withdrawn. A fence that cannot move proves nothing.
func TestDocumentsHoldWithoutTheStore(t *testing.T) {
	d := newDocumented(t)
	if done, err := d.publish(t, kept(t, bound), nil); !done || err != nil {
		t.Fatal(done, err)
	}
	statuses, claimed := d.statuses, len(d.claimed)
	if err := d.Hold(t.Context()); err != nil || d.Served().Kind != settings.ServedNone || d.svc.activation.Revision != 2 || d.statuses != statuses || len(d.claimed) != claimed {
		t.Fatal(err, d.Served().Kind, d.svc.activation.Revision)
	}
	d.svc.activation.Exhausted = true
	if err := d.Hold(t.Context()); err == nil {
		t.Fatal("a failed hold reads as proven")
	}
}

func TestOnlySuccessfulPublicationsAndAmendmentsWakeTheReader(t *testing.T) {
	d := newDocumented(t)
	wakes := 0
	d.Published = func() {
		if d.Served().Publication == nil {
			t.Fatal("woke before publication")
		}
		wakes++
	}
	saved := kept(t, bound)
	if done, err := d.publish(t, saved, nil); !done || err != nil || wakes != 1 {
		t.Fatal(done, err, wakes)
	}
	d.fails = errors.New("unavailable")
	if done, err := d.Amend(t.Context(), saved, nil); done || err == nil || wakes != 1 {
		t.Fatal(done, err, wakes)
	}
	d.fails = nil
	if done, err := d.Amend(t.Context(), saved, &settings.Controls{ExecutableSHA256: "x"}); !done || err != nil || wakes != 2 {
		t.Fatal(done, err, wakes)
	}
	if done, err := d.publish(t, saved, nil); !done || err != nil || wakes != 3 {
		t.Fatal(done, err, wakes)
	}
}
