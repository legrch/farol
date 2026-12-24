package inspection

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// fakeStores is a labelled double for both ports. It records each call and
// runs the visitor synchronously, as the real stores do while locked.
type fakeStores struct {
	calls     []string
	err       error
	session   string
	expected  any
	selection repo.ClosedMutationSelection
	empty     *repo.ClosedEmptyInspection
}

func (f *fakeStores) InspectAccess(_ context.Context, root string, binding repo.ClosedAccessBinding, expected [32]byte, visit func(repo.ClosedAccessInspection) error) error {
	f.calls = append(f.calls, "access:"+root)
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedAccessInspection{Binding: binding, Digest: expected})
}

func (f *fakeStores) InspectSettled(_ context.Context, root repo.ClosedMutationRoot, selection repo.ClosedMutationSelection, expected []repo.ClosedSettledRecord, visit func(repo.ClosedSettledInspection) error) error {
	f.calls, f.selection, f.expected = append(f.calls, "settled:"+root.Path), selection, expected
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedSettledInspection{Root: root})
}

func (f *fakeStores) InspectInterrupted(_ context.Context, root repo.ClosedMutationRoot, selection repo.ClosedMutationSelection, expected []repo.ClosedSettledRecord, visit func(repo.ClosedInterruptedInspection) error) error {
	f.calls, f.selection, f.expected = append(f.calls, "interrupted:"+root.Path), selection, expected
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedInterruptedInspection{Root: root})
}

func (f *fakeStores) InspectPreserved(_ context.Context, root repo.ClosedMutationRoot, selection repo.ClosedMutationSelection, expected []repo.ClosedPreservedRecord, visit func(repo.ClosedPreservedInspection) error) error {
	f.calls, f.selection, f.expected = append(f.calls, "preserved:"+root.Path), selection, expected
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedPreservedInspection{Root: root})
}

func (f *fakeStores) InspectPreservedAfterRestart(_ context.Context, root repo.ClosedMutationRoot, selection repo.ClosedMutationSelection, expected []repo.ClosedPreservedRecord, session string, visit func(repo.ClosedPreservedInspection) error) error {
	f.calls, f.selection, f.expected, f.session = append(f.calls, "restart:"+root.Path), selection, expected, session
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedPreservedInspection{Root: root})
}

func (f *fakeStores) InspectClosedEmpty(_ context.Context, root repo.ClosedMutationRoot, visit func(repo.ClosedEmptyInspection) error) error {
	f.calls = append(f.calls, "closed-empty:"+root.Path)
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedEmptyInspection{Root: root})
}

func (f *fakeStores) InspectOwner(_ context.Context, root repo.ClosedMutationRoot, selection repo.ClosedMutationSelection, expected []repo.ClosedOwnerRecord, visit func(repo.ClosedOwnerInspection) error) error {
	f.calls, f.selection, f.expected = append(f.calls, "owner:"+root.Path), selection, expected
	if f.err != nil {
		return f.err
	}
	return visit(repo.ClosedOwnerInspection{Root: root})
}

func (f *fakeStores) InspectEmpty(_ context.Context, root repo.ClosedMutationRoot) (*repo.ClosedEmptyInspection, error) {
	f.calls = append(f.calls, "empty:"+root.Path)
	return f.empty, f.err
}

func TestServiceDelegatesOnceAndVisitsSynchronously(t *testing.T) {
	f := &fakeStores{empty: &repo.ClosedEmptyInspection{LockInode: 9}}
	s := New(f, f)
	ctx := context.Background()
	root := repo.ClosedMutationRoot{Path: "/computer", Device: 1, Inode: 2, OwnerUID: 3}
	selection := repo.ClosedMutationSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	settled := []repo.ClosedSettledRecord{{Key: "settled"}}
	preserved := []repo.ClosedPreservedRecord{{Key: "preserved"}}
	owner := []repo.ClosedOwnerRecord{{Key: "owner"}}
	visits := 0
	if r, err := s.InspectAccess(ctx, InspectAccessQuery{Root: "/computer", Binding: repo.ClosedAccessBinding{ProfileID: "profile"}, Expected: [32]byte{1}, Visit: func(v repo.ClosedAccessInspection) error {
		visits++
		if v.Binding.ProfileID != "profile" || v.Digest != ([32]byte{1}) {
			t.Fatal("access query not passed through", v)
		}
		return nil
	}}); err != nil || r == nil {
		t.Fatal(err)
	}
	if r, err := s.InspectSettled(ctx, InspectSettledQuery{Root: root, Selection: selection, Expected: settled, Visit: func(v repo.ClosedSettledInspection) error { visits++; return nil }}); err != nil || r == nil || !reflect.DeepEqual(f.expected, settled) || f.selection != selection {
		t.Fatal("settled", err)
	}
	if r, err := s.InspectInterrupted(ctx, InspectInterruptedQuery{Root: root, Selection: selection, Expected: settled, Visit: func(repo.ClosedInterruptedInspection) error { visits++; return nil }}); err != nil || r == nil || !reflect.DeepEqual(f.expected, settled) {
		t.Fatal("interrupted", err)
	}
	if r, err := s.InspectPreserved(ctx, InspectPreservedQuery{Root: root, Selection: selection, Expected: preserved, Visit: func(repo.ClosedPreservedInspection) error { visits++; return nil }}); err != nil || r == nil || !reflect.DeepEqual(f.expected, preserved) {
		t.Fatal("preserved", err)
	}
	if r, err := s.InspectPreserved(ctx, InspectPreservedQuery{Root: root, Selection: selection, Expected: preserved, BeforeBootSession: "boot-session", Visit: func(repo.ClosedPreservedInspection) error { visits++; return nil }}); err != nil || r == nil || f.session != "boot-session" {
		t.Fatal("preserved after restart", err)
	}
	if r, err := s.InspectClosedEmpty(ctx, InspectClosedEmptyQuery{Root: root, Visit: func(repo.ClosedEmptyInspection) error { visits++; return nil }}); err != nil || r == nil {
		t.Fatal("closed empty", err)
	}
	if r, err := s.InspectOwner(ctx, InspectOwnerQuery{Root: root, Selection: selection, Expected: owner, Visit: func(repo.ClosedOwnerInspection) error { visits++; return nil }}); err != nil || r == nil || !reflect.DeepEqual(f.expected, owner) {
		t.Fatal("owner", err)
	}
	if r, err := s.InspectEmpty(ctx, InspectEmptyQuery{Root: root}); err != nil || r.Inspection != *f.empty {
		t.Fatal("empty", err)
	}
	want := []string{"access:/computer", "settled:/computer", "interrupted:/computer", "preserved:/computer", "restart:/computer", "closed-empty:/computer", "owner:/computer", "empty:/computer"}
	if !reflect.DeepEqual(f.calls, want) || visits != 7 {
		t.Fatal(f.calls, visits)
	}
}

func TestServiceReturnsStoreAndVisitorErrorsUnchanged(t *testing.T) {
	stored := errors.New("store refused")
	f := &fakeStores{err: stored}
	s := New(f, f)
	ctx := context.Background()
	checks := map[string]error{}
	_, checks["access"] = s.InspectAccess(ctx, InspectAccessQuery{})
	_, checks["settled"] = s.InspectSettled(ctx, InspectSettledQuery{})
	_, checks["interrupted"] = s.InspectInterrupted(ctx, InspectInterruptedQuery{})
	_, checks["preserved"] = s.InspectPreserved(ctx, InspectPreservedQuery{})
	_, checks["restart"] = s.InspectPreserved(ctx, InspectPreservedQuery{BeforeBootSession: "boot"})
	_, checks["closed-empty"] = s.InspectClosedEmpty(ctx, InspectClosedEmptyQuery{})
	_, checks["owner"] = s.InspectOwner(ctx, InspectOwnerQuery{})
	_, checks["empty"] = s.InspectEmpty(ctx, InspectEmptyQuery{})
	for name, err := range checks {
		if err != stored {
			t.Fatal(name, err)
		}
	}
	visitor := errors.New("visitor refused")
	f.err = nil
	if _, err := s.InspectSettled(ctx, InspectSettledQuery{Visit: func(repo.ClosedSettledInspection) error { return visitor }}); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
	f.empty = nil
	if r, err := s.InspectEmpty(ctx, InspectEmptyQuery{}); r != nil || err != ErrUnavailable {
		t.Fatal("empty result without inspection accepted", err)
	}
}

func TestServiceWithoutStoresIsUnavailable(t *testing.T) {
	ctx := context.Background()
	for _, s := range []*Service{nil, New(nil, nil)} {
		errs := []error{}
		_, err := s.InspectAccess(ctx, InspectAccessQuery{})
		errs = append(errs, err)
		_, err = s.InspectSettled(ctx, InspectSettledQuery{})
		errs = append(errs, err)
		_, err = s.InspectInterrupted(ctx, InspectInterruptedQuery{})
		errs = append(errs, err)
		_, err = s.InspectPreserved(ctx, InspectPreservedQuery{})
		errs = append(errs, err)
		_, err = s.InspectClosedEmpty(ctx, InspectClosedEmptyQuery{})
		errs = append(errs, err)
		_, err = s.InspectOwner(ctx, InspectOwnerQuery{})
		errs = append(errs, err)
		_, err = s.InspectEmpty(ctx, InspectEmptyQuery{})
		errs = append(errs, err)
		for i, err := range errs {
			if err != ErrUnavailable {
				t.Fatal(i, err)
			}
		}
	}
}
