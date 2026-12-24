package selftest

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/transport/desktop"
)

// markerRepository is a marker repository the adapter only hands on.
type markerRepository struct{ repo.SelfTestMarkerRepository }

func TestMarkerBeginRefusesASelectionTheServiceRefused(t *testing.T) {
	r := &rig{selectErr: errors.New("refused")}
	if got := r.call(t, "computer.selftest.marker.begin", desktop.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "refused COMPUTER_SELFTEST_UNAVAILABLE " {
		t.Fatal(got)
	}
	if !slices.Equal(r.calls, []string{"slot", "select work " + testOperation + " 3"}) {
		t.Fatal("the store was read after a refused selection", r.calls)
	}
}

func TestMarkerBeginWithoutAMarkerStoreIsUnavailable(t *testing.T) {
	r := &rig{execution: &selftestsvc.Execution{}}
	if got := r.call(t, "computer.selftest.marker.begin", desktop.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " {
		t.Fatal(got)
	}
	if !slices.Equal(r.calls, []string{"slot", "select work " + testOperation + " 3", "repository"}) {
		t.Fatal("calls", r.calls)
	}
}

// An execution that does not admit its marker now is unknown: the adapter
// never turns it into a refusal or a retry.
func TestMarkerBeginNotAdmittedIsUnknown(t *testing.T) {
	r := &rig{execution: &selftestsvc.Execution{}, repo: markerRepository{}}
	if got := r.call(t, "computer.selftest.marker.begin", desktop.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "unknown COMPUTER_SELFTEST_MARKER_UNKNOWN " {
		t.Fatal(got)
	}
}

func TestReserveRefusesWithoutARetainedSelectionOrLiveMarker(t *testing.T) {
	for name, r := range map[string]*rig{
		"never selected":   {selectErr: errors.New("not retained")},
		"no live marker":   {execution: &selftestsvc.Execution{}},
		"no execution yet": {},
	} {
		if got := r.call(t, "computer.selftest.reserve", desktop.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "refused COMPUTER_SELFTEST_UNAVAILABLE " {
			t.Fatal(name, got)
		}
		if !slices.Equal(r.calls, []string{"slot", "reserved work " + testOperation + " 3"}) {
			t.Fatal(name, r.calls)
		}
	}
}

// The request's publication reaches the selection field by field.
func TestPublicationKeepsEveryField(t *testing.T) {
	got := publication(testPublication)
	if got.Fence != "1" || got.StoreRevision != "4" || got.SettingsRevision != "8" || got.Generation != "3" || got.ApprovalDigest != testPublication.ApprovalDigest || got.PublishOperationID != "publication" {
		t.Fatal(got)
	}
}
