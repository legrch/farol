package policy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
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
	serve := func(d *document.Object) peer.Served {
		publisher, err := a.Withdraw(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if a.Served().Kind != "none" {
			t.Fatal("a withdrawn approval is still served")
		}
		if err := publisher.Publish(t.Context(), d); err != nil {
			t.Fatal(err)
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
	if got := serve(kept(t, bound)); got.Kind != "granted" || len(approvals[1].Workspaces) != 1 || approvals[1].ComputerID != computerID {
		t.Fatalf("a verified folder: %+v", got)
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
	m := new(Measured)
	m.Enable(true)
	var told []wire.ComputerAuthorityPublishRequest
	var named []connector.Publication
	amended, fail := true, error(nil)
	a := &Authority{
		Replace: func(_ context.Context, served connector.Publication, request wire.ComputerAuthorityPublishRequest) (bool, error) {
			named, told = append(named, served), append(told, request)
			return amended, fail
		},
		Now: func() time.Time { return time.UnixMilli(2000) }, Measured: m,
	}
	saved := kept(t, "")
	m.read(checked("/bin/codex", strings.Repeat("a", 64)))
	if err := a.Amend(t.Context(), saved); err != nil || len(told) != 0 || !m.behind() {
		t.Fatal("nothing is served", err, len(told))
	}
	a.serve(peer.Served{Kind: peer.ServedEmpty, Publication: &connector.Publication{Fence: "3", SettingsRevision: "9"}})
	if err := a.Amend(t.Context(), saved); err != nil || len(told) != 0 {
		t.Fatal("another revision is served", err, len(told))
	}
	a.serve(peer.Served{Kind: peer.ServedEmpty, Publication: &connector.Publication{Fence: "3", SettingsRevision: "1"}})
	fail = errors.New("lost")
	if err := a.Amend(t.Context(), saved); !errors.Is(err, fail) || !m.behind() {
		t.Fatal("a failed amendment", err)
	}
	fail, amended = nil, false
	if err := a.Amend(t.Context(), saved); err != nil || !m.behind() {
		t.Fatal("a publication that is gone", err)
	}
	amended = true
	if err := a.Amend(t.Context(), saved); err != nil || m.behind() {
		t.Fatal("an amendment", err)
	}
	last := told[len(told)-1]
	if named[len(named)-1].Fence != "3" || last.SettingsRevision != "1" || last.TaskCurrentSettings.NowMillis != "2000" ||
		last.TaskCurrentSettings.Controls == nil || !strings.HasPrefix(last.TaskCurrentSettings.Snapshot, `{"status":"parsed"`) {
		t.Fatalf("told %+v %+v", named, last)
	}
}
