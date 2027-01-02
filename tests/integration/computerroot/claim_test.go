package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Drop the receipt only after the fake workspace has checked its lease and
// performed the effect. A missing terminal save alone could leave a known result.
type lostMutationReceipt struct {
	*chatMutationNative
}

func (n lostMutationReceipt) Mutate(ctx context.Context, in clientport.MutationRequest) (*mutation.Receipt, error) {
	if _, err := n.chatMutationNative.Mutate(ctx, in); err != nil {
		return nil, err
	}
	return nil, errors.New("controlled loss of workspace receipt")
}

// One operation ID claims one effect of the root, whoever asks for it. The ID of
// a connector or a Settings mutation stays claimed while the mutation is held
// between its claim and its effect ("claimed"), inside its effect ("pending") and
// after an unknown outcome ("after-unknown"): a publication, an admission or
// any other effect that claims the same ID is refused and starts nothing.
func TestAMutationHoldsItsOperationClaimAgainstEveryOtherEffect(t *testing.T) {
	for _, entry := range []string{"connector", "settings"} {
		for _, when := range []string{"claimed", "pending", "after-unknown"} {
			t.Run(entry+"/"+when, func(t *testing.T) {
				f := newSharedClaimFixture(t)
				claim := func() sharedMutationResult { return sharedMutationResult{err: f.root.claim("shared")} }
				var original, duplicate sharedMutationResult
				switch when {
				case "claimed":
					original, duplicate = replayAfterClaim(t, f.ctx, f.root, f.journal, f.native, f.entries[entry], claim)
				case "pending":
					original, duplicate = replayDuringMutation(t, f.ctx, f.native, f.entries[entry], claim)
				default:
					original = f.entries[entry]()
					duplicate = claim()
				}
				if original.err != nil || original.phase != "outcome_unknown" {
					t.Fatal("missing uncertainty after lost receipt", original.phase, original.err)
				}
				claims := operationClaims(f.root)
				for _, refused := range []sharedMutationResult{duplicate, claim()} {
					if !refused.claimed() {
						t.Fatal("another effect claimed the ID of a mutation", refused.err)
					}
				}
				if operationClaims(f.root) != claims || f.journal.admits != 1 || f.native.calls != 1 || f.journal.saves != 1 {
					t.Fatal("a refused claim moved the mutation", operationClaims(f.root)-claims, f.journal.admits, f.native.calls, f.journal.saves)
				}
			})
		}
	}
}

// sharedClaimFixture is one real root whose connector and Settings mutations use
// the operation ID "shared", over a workspace that loses every receipt.
type sharedClaimFixture struct {
	ctx     context.Context
	root    *ComputerIngress
	journal *chatMutationJournal
	native  *chatMutationNative
	entries map[string]func() sharedMutationResult
}

type sharedMutationResult struct {
	phase string
	err   error
}

// claimed reports the refusal of an operation ID that is already claimed.
func (r sharedMutationResult) claimed() bool {
	var failure *domain.WorkspaceFailure
	return r.phase == "" && errors.As(r.err, &failure) && failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "authority-store" && failure.Retry == "never"
}

func newSharedClaimFixture(t *testing.T) sharedClaimFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	s, access, _, _, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	in.Publication = s.root.approve(access.approval)
	deps, journal, native := chatMutationDependencies()
	deps.Native = lostMutationReceipt{native}
	var err error
	s.root.mutations, err = settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, "open", in); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	slot := connectorSlotHandle(t, s)
	connector := func() sharedMutationResult {
		out, err := s.mutate(ctx, slot, "shared", "connector-call", connectorWriteFixture())
		if out == nil {
			return sharedMutationResult{err: err}
		}
		return sharedMutationResult{out.Phase, err}
	}
	settings := func() sharedMutationResult {
		edit := wire.ComputerSettingsEditRequest{
			Publication:    in.Publication,
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("b", 64),
			Edits: []wire.ComputerTextEdit{{
				OldText: "old",
				NewText: "new",
			}},
		}
		// The owner execution takes its deadline from the context; the
		// fixture clock is far past the bounded test context's wall deadline.
		out, err := s.mutations().edit(context.WithoutCancel(ctx), "shared", edit)
		if out == nil {
			return sharedMutationResult{err: err}
		}
		return sharedMutationResult{out.Phase, err}
	}
	return sharedClaimFixture{
		ctx:     ctx,
		root:    s.root,
		journal: journal,
		native:  native,
		entries: map[string]func() sharedMutationResult{
			"connector": connector,
			"settings":  settings,
		},
	}
}

// replayAfterClaim holds the first entry after its claim and before its
// effect, at the mutation journal's admission, and runs the replay there.
func replayAfterClaim(t *testing.T, ctx context.Context, root *ComputerIngress, journal *chatMutationJournal, native *chatMutationNative, start, replay func() sharedMutationResult) (sharedMutationResult, sharedMutationResult) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	journal.beforeAdmit = func() {
		journal.beforeAdmit = nil
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	done := make(chan sharedMutationResult, 1)
	go func() { done <- start() }()
	select {
	case <-entered:
		if !operationClaimed(root, "shared") || native.calls != 0 {
			close(release)
			<-done
			t.Fatal("first entry was not held between its claim and its effect")
		}
		duplicate := replay()
		calls := native.calls
		close(release)
		original := <-done
		if ctx.Err() != nil || calls != 0 {
			t.Fatal("duplicate waited for the original or started an effect", ctx.Err(), calls)
		}
		return original, duplicate
	case early := <-done:
		t.Fatal("first entry never reached its effect", early.phase, early.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return sharedMutationResult{}, sharedMutationResult{}
}

func replayDuringMutation(t *testing.T, ctx context.Context, native *chatMutationNative, start, replay func() sharedMutationResult) (sharedMutationResult, sharedMutationResult) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	native.after = func() {
		native.after = nil
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	done := make(chan sharedMutationResult, 1)
	go func() { done <- start() }()
	select {
	case <-entered:
		duplicate := replay()
		close(release)
		original := <-done
		if ctx.Err() != nil {
			t.Fatal("duplicate waited for the original receipt", ctx.Err())
		}
		return original, duplicate
	case early := <-done:
		t.Fatal("first entry never reached the workspace", early.phase, early.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return sharedMutationResult{}, sharedMutationResult{}
}
