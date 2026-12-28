package policy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

const computerID = "00000000-0000-4000-8000-000000000001"

func kept(t *testing.T, folder string) *document.Object {
	t.Helper()
	first, err := document.Default(computerID)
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

func TestAuthorityPublishesTheSavedApproval(t *testing.T) {
	var published []wire.ComputerAuthorityPublishRequest
	var approvals []authority.Approval
	var operations int
	fail := error(nil)
	a := &Authority{
		Deactivate: func(context.Context, string) (*wire.ComputerAuthorityDeactivateResponse, error) {
			return &wire.ComputerAuthorityDeactivateResponse{Fence: "3", StoreRevision: "7"}, fail
		},
		Publish: func(_ context.Context, _ string, approval authority.Approval, request wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
			approvals, published = append(approvals, approval), append(published, request)
			return &wire.ComputerAuthorityPublication{Fence: request.Fence}, nil
		},
		NewID: func() (string, error) { operations++; return "operation", nil },
		Now:   func() time.Time { return time.UnixMilli(1000) },
	}
	if a.Served().Kind != "none" {
		t.Fatal("something is served before a publication")
	}
	// What was measured travels as it is given, and nothing where nothing is.
	var measured *settings.Controls
	serve := func(d *document.Object) peer.Served {
		publisher, err := a.Withdraw(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if a.Served().Kind != "none" {
			t.Fatal("a withdrawn approval is still served")
		}
		acknowledged, err := publisher.Publish(t.Context(), d, measured)
		if err != nil || acknowledged != (a.Served().Publication != nil) {
			t.Fatal(acknowledged, err)
		}
		return a.Served()
	}
	if got := serve(kept(t, "")); got.Kind != "empty" || got.Publication.Fence != "3" {
		t.Fatalf("an empty selection: %+v", got)
	}
	request := published[0]
	if request.ExpectedStoreRevision != "7" || request.SettingsRevision != "1" || !*request.RenewableOwnerConsent ||
		request.TaskCurrentSettings.NowMillis != "1000" || !strings.HasPrefix(request.TaskCurrentSettings.Snapshot, `{"status":"parsed"`) {
		t.Fatalf("request: %+v", request)
	}
	// Folders without a verified identity are not an empty selection.
	if got := serve(kept(t, unbound)); got.Kind != "none" || len(published) != 1 {
		t.Fatalf("unbound folders: %+v %d", got, len(published))
	}
	if request.TaskCurrentSettings.Controls != nil {
		t.Fatal("a measurement was invented")
	}
	measured = &settings.Controls{ExecutableSHA256: "x", MessageLacking: true, Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}
	if got := serve(kept(t, bound)); got.Kind != "granted" || len(approvals[1].Workspaces) != 1 || approvals[1].ComputerID != computerID {
		t.Fatalf("a verified folder: %+v", got)
	}

	if got := published[1].TaskCurrentSettings.Controls; got == nil || got.ExecutableSha256 != "x" || got.MessageLacking == nil || !*got.MessageLacking || got.Message != nil ||
		got.Interrupt == nil || *got.Interrupt != (wire.TaskSourceControl{Kind: "k", Protocol: "p", BaseSchemaSha256: "b", SchemaSha256: "s"}) {
		t.Fatalf("the measurement: %+v", got)
	}

	// A longer list than an approval holds is published to nobody.
	first := kept(t, bound).List("computer.workspaces")[0].(*document.Object)
	folders := []any{}
	for i := range authority.ApprovedWorkspaces + 1 {
		folders = append(folders, first.With("workspaceId", fmt.Sprintf("00000000-0000-4000-8000-%012d", i+10)).With("root", fmt.Sprint("/a", i)))
	}
	sent := len(published)
	if got := serve(kept(t, bound).With("computer.workspaces", folders)); got.Kind != "none" || len(published) != sent {
		t.Fatalf("a longer list: %+v %d", got, len(published))
	}

	// So is a document with more excluded paths in all than an approval holds.
	excluded := []any{}
	for i := range authority.ApprovedExclusions + 1 {
		excluded = append(excluded, fmt.Sprintf("/a/p%d", i))
	}
	longer := kept(t, bound).With("computer.workspaces", []any{first.With("excludedPaths", excluded)})
	if got := serve(longer); got.Kind != "none" || len(published) != sent {
		t.Fatalf("more excluded paths: %+v %d", got, len(published))
	}

	fail = errors.New("lost")
	if _, err := a.Withdraw(t.Context()); err == nil || a.Served().Kind != "none" {
		t.Fatalf("a lost withdrawal: %v %+v", err, a.Served())
	}
}

// An amendment tells the publication that serves the document what was measured
// since, and nothing is withdrawn or published for it.
func TestAnAmendmentTellsTheServingPublication(t *testing.T) {
	var told []wire.ComputerAuthorityPublishRequest
	var named []connector.Publication
	takes, fail := true, error(nil)
	a := &Authority{
		Replace: func(_ context.Context, served connector.Publication, request wire.ComputerAuthorityPublishRequest) (bool, error) {
			named, told = append(named, served), append(told, request)
			return takes, fail
		},
		Now: func() time.Time { return time.UnixMilli(2000) },
	}
	saved, measured := kept(t, ""), &settings.Controls{ExecutableSHA256: "x"}
	if amended, err := a.Amend(t.Context(), saved, measured); err != nil || amended || len(told) != 0 {
		t.Fatal("nothing is served", amended, err, len(told))
	}
	// Writes that moved nothing left it serving a later revision of the document.
	a.serve(peer.Served{Kind: peer.ServedEmpty, Publication: &connector.Publication{Fence: "3", SettingsRevision: "0"}})
	takes, fail = false, errors.New("lost")
	if amended, err := a.Amend(t.Context(), saved, measured); !errors.Is(err, fail) || amended {
		t.Fatal("a failed amendment", err)
	}
	fail = nil
	if amended, err := a.Amend(t.Context(), saved, measured); err != nil || amended {
		t.Fatal("a publication that is gone", err)
	}
	takes = true
	if amended, err := a.Amend(t.Context(), saved, measured); err != nil || !amended {
		t.Fatal("an amendment", err)
	}
	last := told[len(told)-1]
	if named[len(named)-1].Fence != "3" || a.Served().Publication.Fence != "3" || last.TaskCurrentSettings.NowMillis != "2000" ||
		last.TaskCurrentSettings.Controls == nil || last.TaskCurrentSettings.Controls.ExecutableSha256 != "x" ||
		!strings.HasPrefix(last.TaskCurrentSettings.Snapshot, `{"status":"parsed"`) {
		t.Fatalf("told %+v %+v", named, last)
	}
}

// The owner of the tasks reads the last measurement on the wire, in a launch without
// settings too.
func TestTheOwnerOfTheTasksReadsTheMeasurement(t *testing.T) {
	if Measured(nil)() != nil || Measured(service.New(service.Dependencies{}))() != nil {
		t.Fatal("something was invented")
	}
}

// Holding asks nothing of the protected store: none is shown served and the
// root's fence is withdrawn. Without one nothing can be proven.
func TestAuthorityHoldsWithoutTheStore(t *testing.T) {
	var cuts int
	a := &Authority{Cut: func(context.Context) error { cuts++; return nil }}
	a.serve(peer.Served{Kind: peer.ServedGranted})
	if err := a.Hold(t.Context()); err != nil || cuts != 1 || a.Served().Kind != peer.ServedNone {
		t.Fatal(err, cuts, a.Served().Kind)
	}
	if err := (&Authority{}).Hold(t.Context()); err == nil {
		t.Fatal("a hold without a fence reads as proven")
	}
	a.Cut = func(context.Context) error { return errors.New("exhausted") }
	if err := a.Hold(t.Context()); err == nil {
		t.Fatal("a failed hold reads as proven")
	}
}
