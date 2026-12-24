package publication

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type selection struct{ name string }

// publishable withdraws the fence once and scripts a Store that accepts
// the expected revision 4 for generation 3.
func publishable(t *testing.T) (*harness, func(context.Context) (*Prepared, error)) {
	t.Helper()
	h := newHarness(t)
	if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
		t.Fatal(err)
	}
	h.status = repo.ApprovalStatus{Revision: 5, Generation: 3, ApprovalPresent: true}
	task := &selection{name: "task"}
	return h, func(context.Context) (*Prepared, error) {
		return &Prepared{Approval: authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3}, Task: task, Fence: "1",
			ExpectedRevision: "4", SettingsRevision: "9", Renewable: true}, nil
	}
}

// A known publication installs one record at the fence it started from,
// with a receipt over the codec's digest of the exact published approval.
func TestPublishInstallsTheAcknowledgedRecord(t *testing.T) {
	h, prepare := publishable(t)
	out, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "op", Prepare: prepare})
	if err != nil {
		t.Fatal(err)
	}
	want := connector.Publication{Fence: "1", StoreRevision: "5", SettingsRevision: "9", Generation: "3", ApprovalDigest: "digest-3", PublishOperationID: "op"}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3}
	known := h.svc.known
	if out.Publication != want || known == nil || known.Publication != want || !reflect.DeepEqual(known.Approval, approval) ||
		known.Task.(*selection).name != "task" || !known.Renewable || known.Current != nil || known.RefreshCount != 0 {
		t.Fatalf("record %+v %+v", out, known)
	}
	if !reflect.DeepEqual(h.claimed, []string{"op"}) || len(h.updates) != 1 || !reflect.DeepEqual(h.updates[0], approval) ||
		len(h.digested) != 1 || !reflect.DeepEqual(h.digested[0], approval) || h.svc.unknown || h.svc.active {
		t.Fatal("effects", h.claimed, h.updates, h.digested)
	}
}

// Prepare runs under the effects gate, after the retirement and context
// checks; every refusal before the claim leaves the Store and the claim
// set untouched.
func TestPublishRefusesBeforeTheClaim(t *testing.T) {
	failed := errors.New("prepare")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	during, stop := context.WithCancel(context.Background())
	for name, tc := range map[string]struct {
		ctx     context.Context
		edit    func(*harness)
		prepare func(func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error)
		want    func(error) bool
		called  bool
	}{
		"retiring":    {edit: func(h *harness) { h.svc.retiring = true }, want: unavailable},
		"nil context": {ctx: nil, want: unavailable},
		"cancelled":   {ctx: cancelled, want: unavailable},
		"no prepare": {prepare: func(func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error) { return nil },
			want: unavailable},
		"prepare refusal": {prepare: func(func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error) {
			return func(context.Context) (*Prepared, error) { return nil, failed }
		}, want: func(err error) bool { return errors.Is(err, failed) }, called: true},
		"nil prepared": {prepare: func(func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error) {
			return func(context.Context) (*Prepared, error) { return nil, nil }
		}, want: unavailable, called: true},
		"cancelled in prepare": {ctx: during, prepare: edit(func(*Prepared) { stop() }), want: unavailable, called: true},
		"fence":                {prepare: edit(func(p *Prepared) { p.Fence = "x" }), want: syntax, called: true},
		"revision":             {prepare: edit(func(p *Prepared) { p.ExpectedRevision = "-1" }), want: syntax, called: true},
		"not withdrawn":        {prepare: edit(func(p *Prepared) { p.Fence = "2" }), want: unavailable, called: true},
		"active":               {edit: func(h *harness) { h.svc.active = true }, want: unavailable, called: true},
		"republished": {edit: func(h *harness) { h.svc.known = &Known{Publication: connector.Publication{Fence: "1"}} },
			want: unavailable, called: true},
		"claim": {edit: func(h *harness) { h.refuse = errStatus }, want: func(err error) bool { return errors.Is(err, errStatus) }, called: true},
	} {
		t.Run(name, func(t *testing.T) {
			h, prepare := publishable(t)
			if tc.edit != nil {
				tc.edit(h)
			}
			if tc.prepare != nil {
				prepare = tc.prepare(prepare)
			}
			called, held := false, false
			var wrapped func(context.Context) (*Prepared, error)
			if prepare != nil {
				wrapped = func(ctx context.Context) (*Prepared, error) {
					called, held = true, mutexHeld(&h.effects)
					return prepare(ctx)
				}
			}
			ctx := tc.ctx
			if ctx == nil && name != "nil context" {
				ctx = context.Background()
			}
			before := h.svc.known
			out, err := h.svc.Publish(ctx, PublishCommand{OperationID: "op", Prepare: wrapped})
			if out != nil || !tc.want(err) || called != tc.called || (called && !held) {
				t.Fatal(out, err, called, held)
			}
			if len(h.claimed) != 0 || len(h.updates) != 0 || h.statuses != 0 || h.svc.known != before || h.svc.unknown {
				t.Fatal("refusal had an effect", h.claimed, h.updates, h.statuses)
			}
		})
	}
}

func unavailable(err error) bool { return errors.Is(err, errUnavailable) }

func syntax(err error) bool {
	var e *strconv.NumError
	return errors.As(err, &e)
}

func edit(change func(*Prepared)) func(func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error) {
	return func(prepare func(context.Context) (*Prepared, error)) func(context.Context) (*Prepared, error) {
		return func(ctx context.Context) (*Prepared, error) {
			p, err := prepare(ctx)
			change(p)
			return p, err
		}
	}
}

// After the claim, only an unknown Store outcome, an unconfirmed Store
// state, a digest failure or a crossed withdrawal poisons the root; nothing
// is installed.
func TestPublishClassifiesTheStoreOutcome(t *testing.T) {
	refused := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	digest := errors.New("digest")
	for name, tc := range map[string]struct {
		edit   func(*harness)
		want   error
		poison bool
	}{
		"known store refusal": {edit: func(h *harness) { h.updateErr = refused }, want: refused},
		"unknown store":       {edit: func(h *harness) { h.updateErr = errUnknownIO }, want: errUnknownIO, poison: true},
		"status error":        {edit: func(h *harness) { h.statusErr = errStatus }, want: errPubUnknown, poison: true},
		"status revision":     {edit: func(h *harness) { h.status.Revision = 6 }, want: errPubUnknown, poison: true},
		"status generation":   {edit: func(h *harness) { h.status.Generation = 4 }, want: errPubUnknown, poison: true},
		"status absent":       {edit: func(h *harness) { h.status.ApprovalPresent = false }, want: errPubUnknown, poison: true},
		"digest":              {edit: func(h *harness) { h.digestErr = digest }, want: digest, poison: true},
		"crossed": {edit: func(h *harness) {
			h.statusErr = nil
			h.afterClaim = func() { h.svc.revision++ }
		}, want: errPubUnknown, poison: true},
	} {
		t.Run(name, func(t *testing.T) {
			h, prepare := publishable(t)
			tc.edit(h)
			out, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "op", Prepare: prepare})
			if out != nil || !errors.Is(err, tc.want) || h.svc.unknown != tc.poison || h.svc.known != nil || len(h.claimed) != 1 {
				t.Fatal(out, err, h.svc.unknown, h.svc.known, h.claimed)
			}
		})
	}
}

// An unknown publication stays unknown: no later publication, renewal or
// claim is accepted, even from a fresh withdrawal over a healthy Store.
func TestPublishOutcomeUnknownStaysUnknown(t *testing.T) {
	for name, fail := range map[string]func(*harness){
		"store":  func(h *harness) { h.updateErr = errUnknownIO },
		"status": func(h *harness) { h.statusErr = errStatus },
	} {
		t.Run(name, func(t *testing.T) {
			h, prepare := publishable(t)
			fail(h)
			if _, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "op", Prepare: prepare}); err == nil {
				t.Fatal("published")
			}
			h.updateErr, h.statusErr = nil, nil
			fence := h.svc.revision
			again := edit(func(p *Prepared) { p.Fence = strconv.FormatUint(fence, 10) })(prepare)
			out, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "again", Prepare: again})
			if out != nil || !errors.Is(err, errUnavailable) || !h.svc.unknown || h.svc.known != nil || len(h.updates) != 1 || len(h.claimed) != 1 {
				t.Fatal(out, err, h.svc.unknown, h.updates, h.claimed)
			}
			if _, err := h.svc.Refresh(context.Background(), RefreshCommand{}); err == nil || len(h.claimed) != 1 {
				t.Fatal("refreshed an unknown root", err)
			}
		})
	}
}

// The publication's own Store revision is the next one: a wrapped revision
// confirms nothing.
func TestPublishNeverConfirmsAWrappedRevision(t *testing.T) {
	h, prepare := publishable(t)
	h.status.Revision = 0
	wrapped := edit(func(p *Prepared) { p.ExpectedRevision = "18446744073709551615" })(prepare)
	out, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "op", Prepare: wrapped})
	if out != nil || !errors.Is(err, errPubUnknown) || !h.svc.unknown || h.svc.known != nil {
		t.Fatal(out, err, h.svc.unknown)
	}
}

// An amendment replaces what one publication carries for another owner. The
// fence, the approval and the receipt stay, and a publication that was
// withdrawn or is another one is left alone.
func TestAmendReplacesOnlyTheCarriedSelection(t *testing.T) {
	h, prepare := publishable(t)
	out, err := h.svc.Publish(context.Background(), PublishCommand{OperationID: "op", Prepare: prepare})
	if err != nil {
		t.Fatal(err)
	}
	before := h.svc.knownCopy()
	selected := func(context.Context, authority.Approval) (any, error) { return &selection{name: "amended"}, nil }
	amend := func(publication connector.Publication, sel func(context.Context, authority.Approval) (any, error)) (bool, error) {
		got, err := h.svc.Amend(context.Background(), AmendCommand{Publication: publication, Select: sel})
		if err != nil {
			return false, err
		}
		return got.Amended, nil
	}
	other := out.Publication
	other.PublishOperationID = "another"
	if amended, err := amend(other, selected); amended || err != nil || h.svc.known.Task.(*selection).name != "task" {
		t.Fatal("another publication", amended, err)
	}
	failed := errors.New("no route")
	if amended, err := amend(out.Publication, func(context.Context, authority.Approval) (any, error) { return nil, failed }); amended || !errors.Is(err, failed) {
		t.Fatal("a failed selection", amended, err)
	}
	if amended, err := amend(out.Publication, selected); !amended || err != nil {
		t.Fatal(amended, err)
	}
	known := h.svc.known
	if known.Task.(*selection).name != "amended" || before.Task.(*selection).name != "task" || known.Publication != out.Publication ||
		!reflect.DeepEqual(known.Approval, before.Approval) || h.svc.revision != 1 || len(h.updates) != 1 || len(h.claimed) != 1 {
		t.Fatalf("record %+v", known)
	}
	// A withdrawal that comes while the selection is made wins.
	amended, err := amend(out.Publication, func(context.Context, authority.Approval) (any, error) {
		if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
		return &selection{name: "late"}, nil
	})
	if amended || err != nil || h.svc.known.Task.(*selection).name != "amended" {
		t.Fatal("a withdrawn publication", amended, err)
	}
}
