package publication

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strconv"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

type selection struct {
	name string
}

// publishable withdraws the fence once and scripts a Store that accepts
// the expected revision 4 for generation 3.
func publishable(t *testing.T) (*harness, func(context.Context) (*publication.Prepared, error)) {
	t.Helper()
	h := newHarness(t)
	if _, err := h.svc.Withdraw(); err != nil {
		t.Fatal(err)
	}
	h.beforeWrite = &repoport.ApprovalStatus{Revision: 4}
	h.status = repoport.ApprovalStatus{
		Revision:        5,
		Generation:      3,
		ApprovalPresent: true,
	}
	task := &selection{name: "task"}
	return h, func(context.Context) (*publication.Prepared, error) {
		return &publication.Prepared{
			Approval: authority.Approval{
				OwnerID:    "owner",
				ComputerID: "computer",
				Generation: 3,
			},
			Task:             task,
			Fence:            "1",
			SettingsRevision: "9",
			Renewable:        true,
		}, nil
	}
}

// A known publication installs one record at the fence it started from,
// with a receipt over the codec's digest of the exact published approval.
func TestPublishInstallsTheAcknowledgedRecord(t *testing.T) {
	h, prepare := publishable(t)
	out, err := h.svc.Publish(context.Background(), capabilityport.DocumentPublishParams{
		Operation: "op",
		Prepare:   prepare,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := identity.Publication{
		Fence:              "1",
		StoreRevision:      "5",
		SettingsRevision:   "9",
		Generation:         "3",
		ApprovalDigest:     "digest-3",
		PublishOperationID: "op",
	}
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
	}
	known := h.svc.known
	if out != want || known == nil || known.Publication != want || !reflect.DeepEqual(known.Approval, approval) ||
		known.Task.(*selection).name != "task" || !known.Renewable || known.Current != nil || known.RefreshCount != 0 {
		t.Fatalf("record %+v %+v", out, known)
	}
	if !reflect.DeepEqual(h.claimed, []string{"op"}) || len(h.updates) != 1 || !reflect.DeepEqual(h.updates[0], approval) ||
		len(h.digested) != 1 || !reflect.DeepEqual(h.digested[0], approval) || h.svc.unknown || h.svc.activation.Active {
		t.Fatal("effects", h.claimed, h.updates, h.digested)
	}
}

// Prepare runs under the effects gate, after the retirement and context
// checks. Only a request at the right fence reads the Store. A refusal
// before the claim spends no operation and writes no approval.
func TestPublishRefusesBeforeTheClaim(t *testing.T) {
	failed := errors.New("prepare")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	during, stop := context.WithCancel(context.Background())
	for name, tc := range map[string]struct {
		ctx      context.Context
		edit     func(*harness)
		prepare  func(func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error)
		want     func(error) bool
		called   bool
		statuses int
	}{
		"retiring":    {edit: func(h *harness) { h.svc.retiring = true }, want: unavailable},
		"nil context": {ctx: nil, want: unavailable},
		"cancelled":   {ctx: cancelled, want: unavailable},
		"no prepare": {prepare: func(func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error) {
			return nil
		},
			want: unavailable},
		"prepare refusal": {
			prepare: func(func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error) {
				return func(context.Context) (*publication.Prepared, error) { return nil, failed }
			},
			want:   func(err error) bool { return errors.Is(err, failed) },
			called: true,
		},
		"nil prepared": {
			prepare: func(func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error) {
				return func(context.Context) (*publication.Prepared, error) { return nil, nil }
			},
			want:   unavailable,
			called: true,
		},
		"cancelled in prepare": {
			ctx:     during,
			prepare: edit(func(*publication.Prepared) { stop() }),
			want:    unavailable,
			called:  true,
		},
		"fence": {prepare: edit(func(p *publication.Prepared) { p.Fence = "x" }), want: syntax, called: true},
		"not withdrawn": {
			prepare: edit(func(p *publication.Prepared) { p.Fence = "2" }),
			want:    unavailable,
			called:  true,
		},
		"active": {edit: func(h *harness) { h.svc.activation.Active = true }, want: unavailable, called: true},
		"republished": {
			edit:   func(h *harness) { h.svc.known = &publication.Known{Publication: identity.Publication{Fence: "1"}} },
			want:   unavailable,
			called: true,
		},
		"claim": {
			edit:     func(h *harness) { h.refuse = errStatus },
			statuses: 1,
			want:     func(err error) bool { return errors.Is(err, errStatus) },
			called:   true,
		},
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
			var wrapped func(context.Context) (*publication.Prepared, error)
			if prepare != nil {
				wrapped = func(ctx context.Context) (*publication.Prepared, error) {
					called, held = true, mutexHeld(&h.effects)
					return prepare(ctx)
				}
			}
			ctx := tc.ctx
			if ctx == nil && name != "nil context" {
				ctx = context.Background()
			}
			before := h.svc.known
			out, err := h.svc.Publish(ctx, capabilityport.DocumentPublishParams{
				Operation: "op",
				Prepare:   wrapped,
			})
			if out != (identity.Publication{}) || !tc.want(err) || called != tc.called || (called && !held) {
				t.Fatal(out, err, called, held)
			}
			if len(h.claimed) != 0 || len(h.updates) != 0 || h.statuses != tc.statuses || h.svc.known != before || h.svc.unknown {
				t.Fatal("refusal had an effect", h.claimed, h.updates, h.statuses)
			}
		})
	}
}

func unavailable(err error) bool {
	return refusal.Is(err, workspace.Unavailable())
}

func syntax(err error) bool {
	var e *strconv.NumError
	return errors.As(err, &e)
}

func edit(change func(*publication.Prepared)) func(func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error) {
	return func(prepare func(context.Context) (*publication.Prepared, error)) func(context.Context) (*publication.Prepared, error) {
		return func(ctx context.Context) (*publication.Prepared, error) {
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
		"status error": {edit: func(h *harness) { h.statusErr = errStatus },
			want:   publication.Unknown(),
			poison: true,
		},
		"status revision": {edit: func(h *harness) { h.status.Revision = 6 },
			want:   publication.Unknown(),
			poison: true,
		},
		"status generation": {edit: func(h *harness) { h.status.Generation = 4 },
			want:   publication.Unknown(),
			poison: true,
		},
		"status absent": {
			edit:   func(h *harness) { h.status.ApprovalPresent = false },
			want:   publication.Unknown(),
			poison: true,
		},
		"digest": {edit: func(h *harness) { h.digestErr = digest }, want: digest, poison: true},
		"crossed": {
			edit: func(h *harness) {
				h.statusErr = nil
				h.afterClaim = func() { h.svc.activation.Revision++ }
			},
			want:   publication.Unknown(),
			poison: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, prepare := publishable(t)
			tc.edit(h)
			out, err := h.svc.Publish(context.Background(), capabilityport.DocumentPublishParams{
				Operation: "op",
				Prepare:   prepare,
			})
			if out != (identity.Publication{}) || !refusal.Is(err, tc.want) || h.svc.unknown != tc.poison || h.svc.known != nil || len(h.claimed) != 1 {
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
			if _, err := h.svc.Publish(context.Background(), capabilityport.DocumentPublishParams{
				Operation: "op",
				Prepare:   prepare,
			}); err == nil {
				t.Fatal("published")
			}
			h.updateErr, h.statusErr = nil, nil
			fence := h.svc.activation.Revision
			again := edit(func(p *publication.Prepared) { p.Fence = strconv.FormatUint(fence, 10) })(prepare)
			out, err := h.svc.Publish(context.Background(), capabilityport.DocumentPublishParams{
				Operation: "again",
				Prepare:   again,
			})
			if out != (identity.Publication{}) || !refusal.Is(err, workspace.Unavailable()) || !h.svc.unknown || h.svc.known != nil || len(h.updates) != 1 || len(h.claimed) != 1 {
				t.Fatal(out, err, h.svc.unknown, h.updates, h.claimed)
			}
			if _, err := h.svc.refreshOnce(context.Background(), refreshCommand{}, nil); err == nil || len(h.claimed) != 1 {
				t.Fatal("refreshed an unknown root", err)
			}
		})
	}
}

func TestPublishRefusesStatusBeforeClaim(t *testing.T) {
	for _, last := range []bool{false, true} {
		h, prepare := publishable(t)
		if last {
			h.beforeWrite.Revision = math.MaxUint64
		} else {
			h.beforeWrite = nil
			h.statusErr = errStatus
		}
		_, err := h.svc.Publish(t.Context(), capabilityport.DocumentPublishParams{
			Operation: "op",
			Prepare:   prepare,
		})
		refused := errors.Is(err, errStatus)
		if last {
			refused = refusal.Is(err, workspace.Unavailable())
		}
		if !refused || len(h.claimed) != 0 || len(h.updates) != 0 || h.statuses != 1 || h.svc.unknown {
			t.Fatal(err, h.claimed, h.updates, h.statuses, h.svc.unknown)
		}
	}
}
