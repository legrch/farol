package publication

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

var renewalNow = time.UnixMilli(1_700_000_000_000)

func renewalApproval(expires time.Time) authority.Approval {
	return authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		FilePolicy: authority.RootScopedFiles,
		Network:    authority.NoNetwork,
		Commands:   authority.NoCommands,
		ExpiresAt:  expires,
	}
}

// renewable is a root with one renewable publication at fence 1 whose
// stored approval expires within the refresh lead time. The owner reads
// return the stored approval, then the renewed one at the next revision.
func renewable(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	if _, err := h.svc.Withdraw(); err != nil {
		t.Fatal(err)
	}
	h.now = renewalNow
	h.identity = authority.PublicationIdentity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	stored := renewalApproval(renewalNow.Add(time.Minute))
	h.svc.known = &publication.Known{
		Publication: identity.Publication{
			Fence:              "1",
			PublishOperationID: "publication",
		},
		Approval:  stored.Clone(),
		Renewable: true,
	}
	h.owner = func(read int) (repoport.ApprovalStatus, *authority.Approval) {
		if read == 1 {
			copy := stored.Clone()
			return repoport.ApprovalStatus{
				Revision:        4,
				Generation:      3,
				ApprovalPresent: true,
			}, &copy
		}
		renewed := h.renewed[len(h.renewed)-1].Clone()
		return repoport.ApprovalStatus{
			Revision:        5,
			Generation:      3,
			ApprovalPresent: true,
		}, &renewed
	}
	return h
}

func (s *slot) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	s.calls++
	// The concrete host guard holds F, then R, across the inspection.
	s.h.fence.Lock()
	defer s.h.fence.Unlock()
	s.h.state.Lock()
	defer s.h.state.Unlock()
	return inspect(s.binding)
}

func (g announcedProjection) Lock() {
	close(g.entering)
	g.RWMutex.Lock()
}

func (g loggedGate) Lock() {
	g.RWGate.Lock()
	*g.log = append(*g.log, "+"+g.name)
}

func (g loggedGate) Unlock() {
	*g.log = append(*g.log, "-"+g.name)
	g.RWGate.Unlock()
}

type attachmentGate struct {
	Gate
	beforeUnlock func()
}

func (g attachmentGate) Unlock() {
	g.beforeUnlock()
	g.Gate.Unlock()
}

func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	older, newer := builtSlot(identity.ChatGPT), builtSlot(identity.ChatGPT)
	recorded := false
	h.svc.state = attachmentGate{&h.state, func() {
		recorded = mutexHeld(&h.state) && h.svc.renewals.get(identity.ChatGPT) == older.Built && older.Renewal == older.Built
	}}
	session.AttachRenewal(older)
	h.svc.state = &h.state
	if !recorded {
		t.Fatal("attach")
	}
	session.AttachRenewal(newer)
	session.DetachRenewal(older)
	if h.svc.renewals.get(identity.ChatGPT) != newer.Built || newer.Renewal != newer.Built {
		t.Fatal("a stale slot detached a newer renewal")
	}
	session.DetachRenewal(newer)
	if h.svc.renewals.get(identity.ChatGPT) != nil {
		t.Fatal("detach")
	}
	session.AttachRenewal(older)
	older.Built = nil
	session.AttachRenewal(older)
	if h.svc.renewals.get(identity.ChatGPT) != nil || older.Renewal != nil {
		t.Fatal("a nil renewal did not detach")
	}
}

func builtSlot(client identity.Client) *Renewals {
	return &Renewals{Built: &Renewal{Host: connector.Host{Client: client}}}
}

func TestBothClientsKeepTheirRenewals(t *testing.T) {
	h, chat, owner := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	first := &Renewals{Built: chat}
	second := *chat
	second.Host.Client = identity.ClaudeLocal
	local := &Renewals{Built: &second}
	session.AttachRenewal(first)
	session.AttachRenewal(local)
	if err := For(h.svc, chat).BeforeAdmission(t.Context()); err != nil || owner.calls != 4 {
		t.Fatal("second client displaced the first", err, owner.calls)
	}
	session.DetachRenewal(first)
	if h.svc.renewals.get(identity.ChatGPT) != nil || h.svc.renewals.get(identity.ClaudeLocal) != &second {
		t.Fatal("detach cleared the wrong client's renewal")
	}
}

func TestStaleDetachKeepsReplacementAcrossClients(t *testing.T) {
	h, chat, _ := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	older := &Renewals{Built: chat}
	replacement := *chat
	newer := &Renewals{Built: &replacement}
	session.AttachRenewal(older)
	session.AttachRenewal(newer)
	local := builtSlot(identity.ClaudeLocal)
	session.AttachRenewal(local)
	session.DetachRenewal(older)
	if err := session.Renew(t.Context(), newer); err != nil || h.svc.renewals.get(identity.ClaudeLocal) != local.Built {
		t.Fatal("stale detach displaced a current slot", err)
	}
}

func TestInvalidClientCannotAttach(t *testing.T) {
	h, chat, _ := attached(t)
	session := Session[*Renewals]{
		Publications: h.svc,
		Slot:         func(slot *Renewals) *Renewals { return slot },
	}
	invalid := builtSlot("unknown")
	session.AttachRenewal(invalid)
	if invalid.Renewal != nil || For(h.svc, chat).BeforeAdmission(t.Context()) != nil {
		t.Fatal("invalid client attached or displaced a valid renewal")
	}
}

func TestCallbacksReportUncertaintyWithoutRetry(t *testing.T) {
	for _, owner := range []bool{false, true} {
		root := newLeasing(t).svc
		root.unknown = true
		renew := For(root, nil).BeforeAdmission
		if owner {
			renew = root.Refresh
		}
		var uncertain *domain.PublicationUncertain
		if err := renew(t.Context()); !errors.As(err, &uncertain) {
			t.Fatal(owner, err)
		}
	}
}

const renewalFolder = "11111111-1111-4111-8111-111111111111"

type localChoices struct {
	grant claude.Grant
	calls int
}

func (c *localChoices) Project(a authority.Approval) *authority.Approval {
	c.calls++
	narrowed, ok := claude.Approve(c.grant, a, nil)
	if !ok {
		return nil
	}
	return &narrowed
}

// Both clients use the same disposable Store. The host guard and folder
// identity are fixtures. No client process runs.
func sharedRenewals(t *testing.T) (*harness, *Renewal, *Renewal, *localChoices) {
	t.Helper()
	h, chat, _ := attached(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(root, accessrepo.Binding{
		ProfileID:  h.identity.ProfileID,
		OwnerID:    h.identity.OwnerID,
		ComputerID: h.identity.ComputerID,
	}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	h.svc.store = accessrepo.NewPublication(func() accessrepo.Held {
		return store
	})
	raw := &h.svc.known.Approval
	raw.Workspaces = []authority.ApprovedWorkspace{{
		WorkspaceID: renewalFolder,
		Root:        "/work",
		Access:      authority.WriteAccess,
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	}}
	raw.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell, authority.Write}
	raw.Commands = authority.FullCommands
	raw.Network = authority.ApprovedNetwork
	if err := store.UpdateApproval(t.Context(), repoport.ApprovalParams{Approval: raw.Clone()}); err != nil {
		t.Fatal(err)
	}
	choices := &localChoices{
		grant: claude.Grant{
			Generation: 1,
			Enabled:    true,
			Commands:   authority.NoCommands,
			Folders: []claude.Folder{{
				WorkspaceID: renewalFolder,
				Access:      authority.WriteAccess,
			}},
		},
	}
	local := *chat
	local.Host.Client = identity.ClaudeLocal
	local.Projection = choices
	narrowed := choices.Project(*raw)
	if narrowed == nil || narrowed.Commands != authority.NoCommands {
		t.Fatal("missing local approval")
	}
	choices.calls = 0
	chat.Seal.Approval = raw.Clone()
	local.Seal.Approval = narrowed.Clone()
	h.svc.renewals.set(local.Host.Client, &local)
	for _, scope := range []*Renewal{chat, &local} {
		id := string(scope.Host.Client)
		a := scope.Seal.Approval
		p, err := store.Admit(t.Context(), repoport.ParticipantParams{
			Revision: storeRevision(t, h),
			Admission: authority.Admission{
				Identity: authority.Identity{
					OwnerID:   a.OwnerID,
					SessionID: id,
					TaskID:    id,
					TaskEpoch: 1,
				},
				AuthorityID:        id,
				ComputerID:         a.ComputerID,
				ComputerGeneration: a.Generation,
				Policy: authority.Policy{
					FilePolicy: a.FilePolicy,
					Workspaces: []authority.Scope{{
						WorkspaceID: renewalFolder,
						Root:        "/work",
						Mode:        authority.Subtree,
						Access:      a.Workspaces[0].Access,
					}},
					Capabilities: a.Capabilities,
					Network:      a.Network,
					Commands:     a.Commands,
					ExpiresAt:    a.ExpiresAt,
				},
			},
			Participant: authority.ParticipantAdmission{
				ParticipantID:     id,
				Role:              authority.Main,
				MutationOwnership: authority.NoOwnership,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		scope.Seal.Participant = p.Clone()
	}
	return h, chat, &local, choices
}

func storeRevision(t *testing.T, h *harness) uint64 {
	t.Helper()
	status, err := h.svc.store.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return status.Revision
}

func checkStored(t *testing.T, h *harness, want authority.Approval, revision uint64, slots ...*Renewal) {
	t.Helper()
	if got := storeRevision(t, h); got != revision {
		t.Fatal("Store revision", got, revision)
	}
	for _, scope := range slots {
		err := h.svc.store.WithSnapshot(t.Context(), repoport.WithSnapshotParams{
			ParticipantID: scope.Seal.Participant.ParticipantID,
			Inspect: func(s authority.Snapshot) error {
				if !reflect.DeepEqual(s.Approval, &want) || !reflect.DeepEqual(s.Participant, &scope.Seal.Participant) {
					t.Fatal("unexpected approval or participant", s.Approval, s.Participant)
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestBothSlotsRenewOnlyTheOwnerExpiry(t *testing.T) {
	h, chat, local, _ := sharedRenewals(t)
	want := h.svc.known.Approval.Clone()
	revision := storeRevision(t, h)
	for _, scope := range []*Renewal{chat, local} {
		h.now = want.ExpiresAt.Add(-time.Minute)
		if err := For(h.svc, scope).BeforeAdmission(t.Context()); err != nil {
			t.Fatal(scope.Host.Client, err)
		}
		want.ExpiresAt = h.now.Add(authority.TaskGrantLifetime)
		revision++
		checkStored(t, h, want, revision, chat, local)
	}
}

func TestLocalRenewalRechecksTheSealedPolicy(t *testing.T) {
	for _, name := range []string{"due", "fresh", "expired", "narrowed", "refused", "withdrawn at write"} {
		t.Run(name, func(t *testing.T) {
			h, chat, local, choices := sharedRenewals(t)
			want := h.svc.known.Approval.Clone()
			revision := storeRevision(t, h)
			calls := 2
			switch name {
			case "fresh":
				h.now = h.now.Add(-time.Hour)
				choices.grant.Enabled = false
				calls = 0
			case "expired":
				h.now = want.ExpiresAt.Add(time.Minute)
			case "narrowed":
				h.afterClaim = func() {
					choices.grant.Folders[0].Access = authority.ReadAccess
				}
			case "refused":
				choices.grant.Enabled = false
				calls = 1
			case "withdrawn at write":
				h.afterClaim = func() {
					choices.grant.Enabled = false
				}
			}
			err := For(h.svc, local).BeforeAdmission(t.Context())
			switch name {
			case "due", "expired":
				want.ExpiresAt = h.now.Add(authority.TaskGrantLifetime)
				revision++
				if !reflect.DeepEqual(h.svc.known.Current, &want) {
					t.Error("renewal receipt", h.svc.known.Current)
				}
				fallthrough
			case "fresh":
				if err != nil {
					t.Error(err)
				}
			default:
				if err == nil || h.svc.unknown {
					t.Error("expected a known refusal", err)
				}
			}
			checkStored(t, h, want, revision, chat, local)
			if choices.calls != calls {
				t.Fatal("projection calls", choices.calls, calls)
			}
		})
	}
}
