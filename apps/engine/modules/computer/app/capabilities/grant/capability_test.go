package grant

import (
	"context"
	"errors"
	"testing"
	"time"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.UnixMilli(1700000000000) }

// memberStore is one participant over one approval. reads fail by their
// position, so a case can fail exactly the readback that follows a write.
type memberStore struct {
	revision uint64
	approval *authority.Approval
	live     *authority.Participant
	calls    []string

	admitErr  error
	revokeErr error
	stopErr   error
	// ownerErr, statusErr and snapshotErr fail the read with that number, from 1.
	ownerErr    map[int]error
	statusErr   map[int]error
	snapshotErr map[int]error
	// admitted runs after the write took effect.
	admitted func(*memberStore, *authority.Participant) *authority.Participant
}

var _ repoport.Participants = (*memberStore)(nil)

func (s *memberStore) count(name string) (n int) {
	for _, call := range s.calls {
		if call == name {
			n++
		}
	}
	return n
}

func (s *memberStore) read(name string, failures map[int]error) error {
	s.calls = append(s.calls, name)
	return failures[s.count(name)]
}

func (s *memberStore) ReadApprovalStatus(context.Context) (repoport.ApprovalStatus, error) {
	if err := s.read("status", s.statusErr); err != nil {
		return repoport.ApprovalStatus{}, err
	}
	return repoport.ApprovalStatus{
		Revision:        s.revision,
		ApprovalPresent: s.approval != nil,
	}, nil
}

func (s *memberStore) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	if err := s.read("owner", s.ownerErr); err != nil {
		return err
	}
	return inspect(repoport.ApprovalStatus{
		Revision:        s.revision,
		ApprovalPresent: s.approval != nil,
	}, s.approval)
}

func (s *memberStore) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	if err := s.read("snapshot", s.snapshotErr); err != nil {
		return err
	}
	v := authority.Snapshot{Approval: s.approval}
	if s.live != nil && s.live.ParticipantID == id {
		v.Participant = s.live
	}
	return inspect(v)
}

func (s *memberStore) AdmitParticipant(_ context.Context, params repoport.AdmitParticipantParams) (*authority.Participant, error) {
	s.calls = append(s.calls, "admit")
	if s.admitErr != nil {
		return nil, s.admitErr
	}
	if params.Revision != s.revision {
		return nil, errors.New("changed revision")
	}
	p := participantOf(*s.approval, params.Admission, params.Participant)
	s.live, s.revision = &p, s.revision+1
	if s.admitted != nil {
		return s.admitted(s, &p), nil
	}
	return &p, nil
}

func (s *memberStore) RevokeParticipant(_ context.Context, id string) error {
	s.calls = append(s.calls, "revoke")
	if s.revokeErr != nil {
		return s.revokeErr
	}
	if s.live == nil || id != s.live.ParticipantID {
		return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "participant")
	}
	s.live, s.revision = nil, s.revision+1
	return nil
}

func (s *memberStore) WithdrawOriginalStopParticipant(_ context.Context, p repoport.WithdrawOriginalStopParticipantParams) error {
	s.calls = append(s.calls, "stop "+p.ParentID+" "+p.ParticipantID)
	return s.stopErr
}

func participantOf(a authority.Approval, admission authority.Admission, bindingID authority.ParticipantAdmission) authority.Participant {
	g, err := authority.Derive(a, admission, fixedClock{}.Now())
	if err != nil {
		panic(err)
	}
	p, err := authority.Create(*g, bindingID)
	if err != nil {
		panic(err)
	}
	return *p
}

func launch() capabilityport.ConnectorLaunch {
	expires := fixedClock{}.Now()
	workspaces := []authority.ApprovedWorkspace{{
		WorkspaceID: "work",
		Root:        "/work",
		Access:      authority.ReadAccess,
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	}}
	return capabilityport.ConnectorLaunch{
		Host: connector.Host{
			Client:    identity.ChatGPT,
			ProfileID: "profile",
		},
		Approval: authority.Approval{
			OwnerID:      "owner",
			ComputerID:   "computer",
			Generation:   3,
			Workspaces:   workspaces,
			Capabilities: []authority.Capability{authority.List},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    expires.Add(time.Hour),
		},
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 7,
			},
			AuthorityID:        "authority",
			ComputerID:         "computer",
			ComputerGeneration: 3,
			Policy: authority.Policy{
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        "/work",
					Mode:        authority.Subtree,
					Access:      authority.ReadAccess,
				}},
				Capabilities: []authority.Capability{authority.List},
				Network:      authority.NoNetwork,
				Commands:     authority.NoCommands,
				ExpiresAt:    expires.Add(time.Minute),
			},
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     "main",
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		},
	}
}

func approvedStore() *memberStore {
	a := launch().Approval
	return &memberStore{
		revision: 5,
		approval: &a,
	}
}

// publishedStore already holds the participant of launch.
func publishedStore() *memberStore {
	s, in := approvedStore(), launch()
	p := participantOf(*s.approval, in.Admission, in.Participant)
	s.live = &p
	return s
}

func over(t *testing.T, s *memberStore) *Capability {
	t.Helper()
	c, err := New(Deps{
		Store:     s,
		ProfileID: "profile",
		Clock:     fixedClock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func failureCode(err error) string {
	var f *domain.AuthorityFailure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

// requireUnconfirmed fails unless err is the unknown publication outcome.
func requireUnconfirmed(t *testing.T, name string, err error) {
	t.Helper()
	if kernel.Of(err) != kernel.Unknown || failureCode(err) != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal(name, "is not an unknown publication:", err)
	}
}

func requireUnavailable(t *testing.T, name string, err error) {
	t.Helper()
	if kernel.Of(err) != kernel.Refused || failureCode(err) != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatal(name, "is not a refusal:", err)
	}
}

func TestNewRefusesAMissingDependency(t *testing.T) {
	for name, d := range map[string]Deps{
		"store":   {ProfileID: "profile", Clock: fixedClock{}},
		"profile": {Store: approvedStore(), Clock: fixedClock{}},
		"clock":   {Store: approvedStore(), ProfileID: "profile"},
	} {
		c, err := New(d)
		if c != nil {
			t.Fatal(name, "composed")
		}
		requireUnavailable(t, name, err)
	}
}
