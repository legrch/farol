package selftest

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// historyLog records every confirmation and disclosure in order; a
// disclosure of refuse is refused.
type historyLog struct {
	calls      []string
	confirmErr error
	refuse     string
	guardErr   error
}

func (l *historyLog) access() HistoryAccess {
	return HistoryAccess{Owner: fileOwner, Invalid: invalid, Unavailable: storeUnavailable,
		Confirm: func(context.Context) error {
			l.calls = append(l.calls, "confirm")
			return l.confirmErr
		},
		Guard: func(context.Context) (Disclosure, error) {
			if l.guardErr != nil {
				return nil, l.guardErr
			}
			return func(_ context.Context, id mutation.Identity, workspace, path string, fn func() error) error {
				l.calls = append(l.calls, id.OperationID+" "+workspace+" "+path)
				if id.OperationID == l.refuse {
					return errInvalid
				}
				return fn()
			}, nil
		}}
}

type historyRepo struct {
	entries []selftest.HistoryEntry
	markers []selftest.MarkerHistoryEntry
	record  *mutation.SelfTestState
	err     error
	reads   int
}

func (r *historyRepo) ListSelfTests(_ context.Context, owner, profile, computer string) ([]selftest.HistoryEntry, error) {
	r.reads++
	if owner != fileOwner.OwnerID || profile != fileOwner.ProfileID || computer != fileOwner.ComputerID {
		return nil, errors.New("another owner")
	}
	return r.entries, r.err
}
func (r *historyRepo) ListSelfTestMarkers(_ context.Context, owner, profile, computer string) ([]selftest.MarkerHistoryEntry, error) {
	r.reads++
	if owner != fileOwner.OwnerID || profile != fileOwner.ProfileID || computer != fileOwner.ComputerID {
		return nil, errors.New("another owner")
	}
	return r.markers, r.err
}
func (r *historyRepo) AdmitSelfTest(context.Context, *mutation.SelfTestState) (repoport.SelfTestAdmission, error) {
	return repoport.SelfTestAdmission{}, errors.New("unexpected admission")
}
func (r *historyRepo) LoadSelfTest(context.Context, mutation.SelfTestBinding) (*mutation.SelfTestState, error) {
	r.reads++
	return r.record, r.err
}
func (r *historyRepo) SaveSelfTest(context.Context, *mutation.SelfTestState) error {
	return errors.New("unexpected save")
}

const (
	parentV2 = "00000000-0000-4000-8000-000000000021"
	parentV4 = "00000000-0000-4000-8000-000000000041"
)

func parentBinding(operation, workspace string, version uint8) mutation.SelfTestBinding {
	return mutation.SelfTestBinding{Identity: fileOwner.identity(mutation.ScopeOwnerSettings, operation), WorkspaceID: workspace, Version: version}
}

func disclosed(operation, suffix, workspace string) string {
	return operation + suffix + " " + workspace + " " + mutation.ScratchPath(operation) + "/check.txt"
}

func TestListMarkersDisclosesOnlyTheWorkspacesCheckedMarkers(t *testing.T) {
	h := newHarness(t, context.Background())
	l := &historyLog{}
	repo := &historyRepo{markers: []selftest.MarkerHistoryEntry{
		{Binding: parentBinding(parentV2, "work", 2), Phase: mutation.SelfTestMarkerSelected},
		{Binding: parentBinding(parentV4, "other", 4), Phase: mutation.SelfTestMarkerSettled},
		{Binding: parentBinding(parentV4, "work", 4), Phase: mutation.SelfTestMarkerSettling},
	}}
	out, err := h.v.ListMarkers(context.Background(), ListMarkersQuery{Workspace: "work", Repository: repo, Access: l.access()})
	if err != nil || len(out.Entries) != 2 || out.Entries[0] != repo.markers[0] || out.Entries[1] != repo.markers[2] {
		t.Fatal(out, err)
	}
	want := []string{"confirm", disclosed(probeID, "-st2-write", "work"), disclosed(parentV2, "-st2-write", "work"), disclosed(parentV4, "-st4-write", "work"), disclosed(probeID, "-st2-write", "work"), "confirm"}
	if len(l.calls) != len(want) {
		t.Fatal(l.calls)
	}
	for i := range want {
		if l.calls[i] != want[i] {
			t.Fatal(i, l.calls[i], want[i])
		}
	}
}

func TestHistoryRefusesAnIncompleteInventory(t *testing.T) {
	foreign := parentBinding(parentV2, "work", 2)
	foreign.Identity.ProfileID = "another"
	for name, c := range map[string]struct {
		workspace string
		edit      func(*historyLog, *historyRepo) repoport.SelfTestHistoryRepository
		want      error
		reads     int
	}{
		"workspace":     {"", func(*historyLog, *historyRepo) repoport.SelfTestHistoryRepository { return nil }, errInvalid, 0},
		"no repository": {"work", func(*historyLog, *historyRepo) repoport.SelfTestHistoryRepository { return nil }, errStore, 0},
		"slot": {"work", func(l *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			l.confirmErr = errInvalid
			return r
		}, errInvalid, 0},
		"lease": {"work", func(l *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			l.guardErr = errInvalid
			return r
		}, errInvalid, 0},
		"probe": {"work", func(l *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			l.refuse = probeID + "-st2-write"
			return r
		}, errInvalid, 0},
		"store": {"work", func(_ *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository { r.err = errInvalid; return r }, errInvalid, 1},
		"foreign": {"work", func(_ *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			r.entries[0].Binding = foreign
			return r
		}, errStore, 1},
		"phase": {"work", func(_ *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			r.entries[0].Phase = "invalid"
			return r
		}, errStore, 1},
		"entry refused": {"work", func(l *historyLog, r *historyRepo) repoport.SelfTestHistoryRepository {
			l.refuse = parentV2 + "-st2-write"
			return r
		}, errInvalid, 1},
	} {
		h := newHarness(t, context.Background())
		l, r := &historyLog{}, &historyRepo{entries: []selftest.HistoryEntry{{Binding: parentBinding(parentV2, "work", 2), Phase: mutation.Completed}}}
		repo := c.edit(l, r)
		if out, err := h.v.ListHistory(context.Background(), ListHistoryQuery{Workspace: c.workspace, Repository: repo, Access: l.access()}); out != nil || !errors.Is(err, c.want) || r.reads != c.reads {
			t.Fatal(name, out, err, r.reads)
		}
	}
	h := newHarness(t, context.Background())
	l, r := &historyLog{}, &historyRepo{entries: []selftest.HistoryEntry{{Binding: parentBinding(parentV2, "work", 2), Phase: mutation.Prepared}}}
	if out, err := h.v.ListHistory(context.Background(), ListHistoryQuery{Workspace: "work", Repository: r, Access: l.access()}); err != nil || len(out.Entries) != 1 || l.calls[len(l.calls)-1] != "confirm" {
		t.Fatal("a checked history refused", out, err)
	}
	if out, err := h.v.ListHistory(context.Background(), ListHistoryQuery{Workspace: "work", Repository: r}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a listing without its access", err)
	}
}

func TestObserveParentDisclosesOnlyTheOriginalRecord(t *testing.T) {
	binding := parentBinding(parentV2, "work", 2)
	record, err := mutation.RestoreSelfTest(binding, mutation.Prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := mutation.RestoreSelfTest(parentBinding(parentV4, "work", 4), mutation.Prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
	foreign := binding
	foreign.Identity.ComputerID = "another"
	for name, c := range map[string]struct {
		binding mutation.SelfTestBinding
		record  *mutation.SelfTestState
		repoErr error
		want    error
		reads   int
	}{
		"missing":  {binding, nil, nil, nil, 1},
		"prepared": {binding, record, nil, nil, 1},
		"crossed":  {binding, other, nil, errStore, 1},
		"foreign":  {foreign, record, nil, errInvalid, 0},
		"store":    {binding, record, errInvalid, errInvalid, 1},
	} {
		h := newHarness(t, context.Background())
		l, r := &historyLog{}, &historyRepo{record: c.record, err: c.repoErr}
		out, err := h.v.ObserveParent(context.Background(), ObserveParentQuery{Binding: c.binding, Repository: r, Access: l.access()})
		if !errors.Is(err, c.want) || out == nil || out.Report.Status != "unknown" || r.reads != c.reads {
			t.Fatal(name, out, err)
		}
		if c.want == nil && (len(l.calls) != 3 || l.calls[1] != disclosed(parentV2, "-st2-write", "work") || l.calls[2] != l.calls[1]) {
			t.Fatal("the read lease was not checked before and after the read", name, l.calls)
		}
	}
}

func TestWriteChildNamesEachVersionsFixtureWrite(t *testing.T) {
	for version, suffix := range map[uint8]string{1: "-st1-write", 2: "-st2-write", 3: "-st3-write", 4: "-st4-write"} {
		child := writeChild(parentBinding(parentV2, "work", version))
		if child.OperationID != parentV2+suffix || child.Scope != mutation.ScopeConnector || child.OwnerID != fileOwner.OwnerID || child.ProfileID != fileOwner.ProfileID || child.ComputerID != fileOwner.ComputerID {
			t.Fatal(version, child)
		}
	}
}
