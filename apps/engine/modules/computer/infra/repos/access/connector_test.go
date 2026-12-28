package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"golang.org/x/sys/unix"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/envelope"
)

func TestNativeConnectorJournalUnknownCommitNeverReturnsOriginal(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.store.disk.syncDirectory = func(int) error { calls++; return unix.EIO }
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if !OutcomeUnknown(err) || out.OriginalPublished || calls != 1 || kernel.Of(err) != kernel.Unknown {
		t.Fatal("unknown publication accepted", out, err, calls)
	}
	if out, err = r.PublishConnector(context.Background(), connectorInput(f)); err == nil || out.OriginalPublished || calls != 1 {
		t.Fatal("poisoned store replayed", out, err, calls)
	}
}

// Admit committed the participant; a failed readback cannot undo it, so the
// publication is unknown, not a refusal, and the readback cause stays reachable.
func TestNativeConnectorJournalReadbackFailureAfterAdmitIsUnknown(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The Store gate never reads ctx again once it holds the committed bytes, so
	// the cancel lands exactly between Admit's success and the readback.
	f.store.disk.syncDirectory = func(fd int) error { cancel(); return unix.Fsync(fd) }
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(ctx, connectorInput(f))
	if err == nil || out.OriginalPublished {
		t.Fatal("failed readback reported an original publication", out, err)
	}
	if kernel.Of(err) != kernel.Unknown {
		t.Fatal("failed readback after a committed Admit is not unknown", err)
	}
	var first *authority.Failure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Retry != "never" {
		t.Fatal("missing publication code", err)
	}
	reached := hasFailureCode(err, "WORKSPACE_REQUEST_CANCELLED")
	if !reached {
		t.Fatal("readback cause is no longer reachable", err)
	}
	if status(t, f.store).Revision != before+1 || snapshot(t, f.store, f.participant.ParticipantID).Participant == nil {
		t.Fatal("participant was not committed")
	}
}

// hasFailureCode walks every branch of err for an authority failure with code.
func hasFailureCode(err error, code string) bool {
	if f, ok := err.(*authority.Failure); ok && f.Code == code {
		return true
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, cause := range wrapped.Unwrap() {
			if hasFailureCode(cause, code) {
				return true
			}
		}
	case interface{ Unwrap() error }:
		return hasFailureCode(wrapped.Unwrap(), code)
	}
	return false
}

// A clean Admit refusal proves nothing was committed: it stays a refusal.
func TestNativeConnectorJournalCleanAdmitRefusalStaysRefused(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("full store published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if kernel.Of(err) != kernel.Refused || OutcomeUnknown(err) {
		t.Fatal("clean Admit refusal became unknown", err)
	}
}

func TestNativeConnectorJournalChangedApprovalRefusesBeforePublication(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	input := connectorInput(f)
	input.Approval.Workspaces = append([]authority.ApprovedWorkspace(nil), input.Approval.Workspaces...)
	input.Approval.Workspaces[0].Root = "/other"
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), input)
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("changed seal published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if kernel.Of(err) != kernel.Refused {
		t.Fatal("pre-publication refusal stopped being a clean refusal", err)
	}
}

func TestNativeConnectorJournalWrongProfileRefusesBeforePublication(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	input := connectorInput(f)
	input.Host.ProfileID = "different-profile"
	before := status(t, f.store).Revision
	out, err := r.PublishConnector(context.Background(), input)
	if err == nil || out.OriginalPublished || status(t, f.store).Revision != before {
		t.Fatal("wrong profile published", out, err)
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if kernel.Of(err) != kernel.Refused {
		t.Fatal("pre-publication refusal stopped being a clean refusal", err)
	}
}

// predecessorAcceptsState encodes how the retained predecessor image (0.5.24,
// main 9de07bcf) opens computer-access.json while it opens the Computer Store.
// Since that commit the reader in state.go/disk.go changed only its bounds,
// and domain/authority is unchanged; so decodeState plus that commit's literal
// bounds (1 MiB file, 256 participants) is its exact reader. A refusal fails
// the predecessor's whole Store constructor.
func predecessorAcceptsState(root string, b Binding) error {
	info, err := os.Lstat(filepath.Join(root, stateName))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 1 || info.Size() > 1024*1024 {
		return errors.New("state file refused")
	}
	raw, err := os.ReadFile(filepath.Join(root, stateName))
	if err != nil {
		return err
	}
	var d document
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || d.Schema != 1 || d.Participants == nil || len(d.Participants) > 256 {
		return errors.New("schema or participant bound refused")
	}
	_, err = decodeState(b, raw)
	return err
}

// A resume writes nothing and reads back only the exact live participant:
// many reconnects keep one durable record, which the predecessor still opens.
// Revoked, never-published, re-identified or re-sealed participants refuse.
func TestNativeConnectorJournalResumeReadsBackOneLiveParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		f.clock.ms.Add(time.Second.Milliseconds()) // time alone moves between reconnects
		input := connectorInput(f)
		input.Host.RuntimeID, input.TurnCorrelation = "runtime-next", "correlation-next"
		input.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Minute)
		out, err := r.ResumeConnector(context.Background(), input)
		if err != nil || out.OriginalPublished || out.Revision != p.Revision || !authority.SameParticipantCeiling(out.Participant, p.Participant) || !out.Participant.Grant.ExpiresAt.Equal(p.Participant.Grant.ExpiresAt) {
			t.Fatalf("resume %d: %+v %v", i, out, err)
		}
	}
	if status(t, f.store).Revision != p.Revision || len(f.store.current.Participants) != 1 {
		t.Fatal("resume wrote")
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
	for name, change := range map[string]func(*repo.ConnectorLaunch){
		"identity":  func(v *repo.ConnectorLaunch) { v.Admission.TaskEpoch++ },
		"authority": func(v *repo.ConnectorLaunch) { v.Admission.AuthorityID = "other-authority" },
		"absent":    func(v *repo.ConnectorLaunch) { v.Participant.ParticipantID = "never-published" },
		"ownership": func(v *repo.ConnectorLaunch) { v.Participant.MutationOwnership = authority.TaskOwnership },
		"capability": func(v *repo.ConnectorLaunch) {
			v.Admission.Policy.Capabilities = []authority.Capability{authority.List}
		},
		"approval": func(v *repo.ConnectorLaunch) {
			v.Approval.Workspaces = append([]authority.ApprovedWorkspace(nil), v.Approval.Workspaces...)
			v.Approval.Workspaces[0].Root = "/other"
		},
		"profile": func(v *repo.ConnectorLaunch) { v.Host.ProfileID = "different-profile" },
	} {
		input := connectorInput(f)
		change(&input)
		if out, err := r.ResumeConnector(context.Background(), input); err == nil || out.Participant.ParticipantID != "" {
			t.Fatal(name, "resumed", out)
		}
	}
	if err = r.WithdrawConnector(context.Background(), f.participant.ParticipantID); err != nil {
		t.Fatal(err)
	}
	revoked := status(t, f.store).Revision
	if out, err := r.ResumeConnector(context.Background(), connectorInput(f)); err == nil || out.Participant.ParticipantID != "" || status(t, f.store).Revision != revoked {
		t.Fatal("revoked participant resumed", out, err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// laterReleaseSnapshot writes the canonical schema-1 snapshot a later release
// may produce once its write bound is lifted: the same encoding, more
// participants than this build writes. It replaces the closed Store's bytes.
func laterReleaseSnapshot(t *testing.T, f stateFixture, participants int) []byte {
	t.Helper()
	s := state{Revision: 9, Generation: f.approval.Generation, SeenApproval: true, Approval: &f.approval, Participants: map[string]retainedParticipant{}}
	for i := range participants {
		admission := f.admission
		admission.AuthorityID = fmt.Sprintf("authority-%d", i)
		g, err := authority.Derive(f.approval, admission, f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		p, err := authority.Create(*g, authority.ParticipantAdmission{ParticipantID: fmt.Sprintf("participant-%d", i), Role: authority.Main, MutationOwnership: authority.NoOwnership})
		if err != nil {
			t.Fatal(err)
		}
		s.Participants[p.ParticipantID] = retainedParticipant{Value: *p, Revoked: i%2 == 0}
	}
	raw, err := json.Marshal(stateDocument(testBinding, s))
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}

// fill admits participants until the store holds its write bound of them, all
// by this holder and none revoked: nothing of it is provably gone.
func fill(t *testing.T, f stateFixture) {
	t.Helper()
	for i := range maxParticipants {
		admission, member := f.admission, f.participant
		admission.AuthorityID, member.ParticipantID = fmt.Sprintf("authority-%d", i), fmt.Sprintf("participant-%d", i)
		if _, err := f.store.Admit(context.Background(), status(t, f.store).Revision, admission, member); err != nil {
			t.Fatal(i, err)
		}
	}
}

// Step one of the two-step bound release: this build READS a snapshot with
// more than 256 participants, as the release after it may write. After such a
// rollback, revocation and other writes that do not grow the count keep
// working and stay canonical; an admission removes what the later release left
// behind and brings the snapshot back within the write bounds.
func TestNativeStoreAboveTheWriteBoundRevokesAndComesBackWithinIt(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	const participants = 300
	raw := laterReleaseSnapshot(t, f, participants)
	t.Logf("%d participants: %d bytes, %d bytes each", participants, len(raw), len(raw)/participants)
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("larger snapshot refused", err)
	}
	if len(store.current.Participants) != participants || snapshot(t, store, "participant-299").Participant == nil || snapshot(t, store, "participant-298").Participant != nil {
		t.Fatal("larger snapshot misread")
	}
	if err = store.RevokeParticipant(context.Background(), status(t, store).Revision, "participant-299"); err != nil {
		t.Fatal("revocation blocked above the write bound", err)
	}
	if err = store.UpdateApproval(context.Background(), status(t, store).Revision, f.approval); err != nil {
		t.Fatal("approval renewal blocked above the write bound", err)
	}
	if err = store.RevokeApproval(context.Background(), status(t, store).Revision); err != nil {
		t.Fatal("approval revocation blocked above the write bound", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("rewritten snapshot refused", err)
	}
	t.Cleanup(func() { store.Close() })
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := marshalDocument(stateDocument(testBinding, store.current))
	if err != nil || !bytes.Equal(canonical, written) || len(store.current.Participants) != participants || !store.current.Participants["participant-299"].Revoked || store.current.Approval != nil || status(t, store).Revision != 12 {
		t.Fatal("non-growing rewrite not durable or not canonical", err)
	}
	// The revocation of the approval keeps its generation, so a later one admits.
	later := f.approval
	later.Generation++
	if err = store.UpdateApproval(context.Background(), status(t, store).Revision, later); err != nil {
		t.Fatal(err)
	}
	admission := f.admission
	admission.ComputerGeneration = later.Generation
	if _, err = store.Admit(context.Background(), status(t, store).Revision, admission, f.participant); err != nil {
		t.Fatal("admission refused for members that are gone", err)
	}
	if len(store.current.Participants) != 1 {
		t.Fatal("gone members stayed", len(store.current.Participants))
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// At the write bound, this build's own writes stay readable by 0.5.24, and the
// 257th participant is refused before publication while all 256 may be in use.
// A revoked one is removed to make room, and keeps answering as it did.
func TestNativeStoreRefusesThe257thParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	ctx, store := context.Background(), f.store
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused this build's write", err)
	}
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Admit(ctx, status(t, store).Revision, f.admission, f.participant)
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(after, written) {
		t.Fatal("257th participant written", err)
	}

	if err = store.RevokeParticipant(ctx, status(t, store).Revision, "participant-1"); err != nil {
		t.Fatal("write at the bound", err)
	}
	if _, err = store.Admit(ctx, status(t, store).Revision, f.admission, f.participant); err != nil {
		t.Fatal("refused while a revoked member holds the place", err)
	}
	if _, saved := store.current.Participants["participant-1"]; saved || len(store.current.Participants) != maxParticipants {
		t.Fatal("the revoked member stayed", len(store.current.Participants))
	}
	if snapshot(t, store, "participant-1").Participant != nil {
		t.Fatal("a removed member reads as live")
	}
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-1", "participant-1"
	_, err = store.Admit(ctx, status(t, store).Revision, admission, member)
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
	before := status(t, store).Revision
	if err = store.RevokeParticipant(ctx, before, "participant-1"); err != nil || status(t, store).Revision != before+1 {
		t.Fatal("a removed member is not revoked as it was", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// longApproval is the fixture's approval over count folders whose paths are
// about length bytes, with the admission of all of them.
func longApproval(f stateFixture, generation uint64, count int, length func(int) int) (authority.Approval, authority.Admission) {
	approval, admission := f.approval, f.admission
	approval.Generation, admission.ComputerGeneration = generation, generation
	approval.Workspaces, admission.Policy.Workspaces = nil, nil
	for i := range count {
		root := fmt.Sprintf("/w%02d", i)
		for len(root) < length(i) {
			root += "/" + strings.Repeat("r", 200)
		}
		id := fmt.Sprintf("work-%d", i)
		approval.Workspaces = append(approval.Workspaces, authority.ApprovedWorkspace{WorkspaceID: id, Root: root, Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: fmt.Sprint(i + 1)}})
		admission.Policy.Workspaces = append(admission.Policy.Workspaces, authority.Scope{WorkspaceID: id, Root: root, Mode: authority.Subtree, Access: authority.ReadAccess})
	}
	return approval, admission
}

// twoApprovals are sixteen folders, then those and sixteen more with longer
// paths: more than one member of the first weighs.
func twoApprovals(f stateFixture) (approval authority.Approval, admission authority.Admission, larger authority.Approval, later authority.Admission) {
	approval, admission = longApproval(f, f.approval.Generation, 16, func(int) int { return 1000 })
	larger, later = longApproval(f, approval.Generation+1, 32, func(i int) int {
		if i < 16 {
			return 1000
		}
		return 4000
	})
	return approval, admission, larger, later
}

func admitAs(f stateFixture, t *testing.T, admission authority.Admission, i int) error {
	t.Helper()
	input, member := admission, f.participant
	input.AuthorityID, member.ParticipantID = fmt.Sprintf("authority-%d", i), fmt.Sprintf("participant-%d", i)
	_, err := f.store.Admit(context.Background(), status(t, f.store).Revision, input, member)
	return err
}

// Many folders reach the byte bound long before the 256 places. There too the
// gone ones make room, for an admission and for a larger approval of the owner,
// and nothing of the running holder is removed for either.
func TestNativeStoreMakesRoomAtTheByteBound(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, later := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, approval); err != nil {
		t.Fatal(err)
	}
	admit := func(i int) error { return admitAs(f, t, admission, i) }
	unchanged := func(write func() error) {
		t.Helper()
		before, err := os.ReadFile(filepath.Join(f.root, stateName))
		if err != nil {
			t.Fatal(err)
		}
		failCode(t, write(), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
		if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(before, after) {
			t.Fatal("a refused write changed the state", err)
		}
	}
	update := func() error { return f.store.UpdateApproval(ctx, status(t, f.store).Revision, larger) }

	held := 0
	for held < maxParticipants && admit(held) == nil {
		held++
	}
	if held < 8 || held >= maxParticipants {
		t.Fatal("not the byte bound", held)
	}
	unchanged(func() error { return admit(held) })
	unchanged(update)

	// One revoked member gives room for one more.
	if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, "participant-0"); err != nil {
		t.Fatal(err)
	}
	if err := admit(held); err != nil {
		t.Fatal("refused while a revoked member holds the room", err)
	}
	if len(f.store.current.Participants) != held {
		t.Fatal("the revoked member stayed", len(f.store.current.Participants))
	}
	// Six revoked members give room for the larger approval.
	unchanged(update)
	for i := 1; i <= 6; i++ {
		if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, fmt.Sprintf("participant-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := update(); err != nil {
		t.Fatal("the approval is refused while revoked members hold the room", err)
	}
	if got := len(f.store.current.Participants); got != held-6 {
		t.Fatal("removed a member of this holder", got, held)
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}

	// The next holder's admissions find the earlier members gone.
	reopen(t, &f)
	admission = later
	next := held + 1
	for next <= maxParticipants && admit(next) == nil {
		next++
	}
	if next > maxParticipants || len(f.store.current.Participants) == 0 {
		t.Fatal("not the byte bound", next, len(f.store.current.Participants))
	}
	reopen(t, &f)
	if err := admit(maxParticipants + 1); err != nil {
		t.Fatal("refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 1 {
		t.Fatal("gone members stayed", len(f.store.current.Participants))
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// A new holder's larger approval is saved though the earlier members fill the
// store.
func TestNativeStoreSavesALargerApprovalOverEarlierMembers(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission, larger, _ := twoApprovals(f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, approval); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxParticipants && admitAs(f, t, admission, i) == nil; i++ {
	}
	reopen(t, &f)
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, larger); err != nil {
		t.Fatal("the owner's approval is refused for members that are gone", err)
	}
	if len(f.store.current.Participants) != 0 {
		t.Fatal("gone members stayed", len(f.store.current.Participants))
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// lapsing ends a write's context once the write has read the time, which is
// after it has decided what to write.
type lapsing struct {
	port.Clock
	end context.CancelFunc
}

func (l lapsing) Now() time.Time {
	l.end()
	return l.Clock.Now()
}

// Room is made by lineage, a delegation is bound like an admission, and a write
// that is refused after it made room removes nothing.
func TestNativeStoreRoomByLineageAndAfterARefusedWrite(t *testing.T) {
	ctx := context.Background()
	delegate := func(t *testing.T, f stateFixture, parent, id string) error {
		t.Helper()
		_, err := f.store.Delegate(ctx, status(t, f.store).Revision, parent, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: id, Role: authority.Agent, MutationOwnership: authority.NoOwnership}})
		return err
	}
	admit := func(t *testing.T, f stateFixture, id string) error {
		t.Helper()
		admission, identity := f.admission, f.participant
		admission.AuthorityID, identity.ParticipantID = "authority-"+id, id
		_, err := f.store.Admit(ctx, status(t, f.store).Revision, admission, identity)
		return err
	}
	revoke := func(t *testing.T, f stateFixture, id string) {
		t.Helper()
		if err := f.store.RevokeParticipant(ctx, status(t, f.store).Revision, id); err != nil {
			t.Fatal(id, err)
		}
	}
	// full fills the places that the named participants leave free.
	full := func(t *testing.T, f stateFixture) {
		t.Helper()
		for i := 0; len(f.store.current.Participants) < maxParticipants; i++ {
			if err := admit(t, f, fmt.Sprintf("filler-%d", i)); err != nil {
				t.Fatal(i, err)
			}
		}
	}
	saved := func(f stateFixture, ids ...string) (found []string) {
		for _, id := range ids {
			if _, ok := f.store.current.Participants[id]; ok {
				found = append(found, id)
			}
		}
		return found
	}
	for name, run := range map[string]func(*testing.T, stateFixture){
		"a delegation at a full live bound": func(t *testing.T, f stateFixture) {
			full(t, f)
			before := f.store.current.Revision
			failCode(t, delegate(t, f, "filler-0", "child"), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if f.store.current.Revision != before || len(f.store.current.Participants) != maxParticipants {
				t.Fatal("a refused delegation changed the state")
			}
		},
		"a removed child is not delegated again, a live sibling stays": func(t *testing.T, f stateFixture) {
			for _, write := range []error{admit(t, f, "parent"), delegate(t, f, "parent", "gone"), delegate(t, f, "gone", "grandchild"), delegate(t, f, "parent", "sibling")} {
				if write != nil {
					t.Fatal(write)
				}
			}
			revoke(t, f, "gone")
			full(t, f)
			if err := admit(t, f, "next"); err != nil {
				t.Fatal("refused while a revoked subtree holds places", err)
			}
			if got := saved(f, "parent", "gone", "grandchild", "sibling", "next"); !slices.Equal(got, []string{"parent", "sibling", "next"}) {
				t.Fatal("removed by lineage", got)
			}
			failCode(t, delegate(t, f, "parent", "gone"), "AUTHORITY_TASK_MISMATCH")
			failCode(t, delegate(t, f, "gone", "other"), "COMPUTER_PARTICIPANT_NOT_FOUND")
			if err := delegate(t, f, "parent", "sibling"); err != nil {
				t.Fatal("the live sibling is not answered", err)
			}
		},
		"a write refused after it made room": func(t *testing.T, f stateFixture) {
			full(t, f)
			revoke(t, f, "filler-1")
			before, err := os.ReadFile(filepath.Join(f.root, stateName))
			if err != nil {
				t.Fatal(err)
			}
			cancelled, cancel := context.WithCancel(ctx)
			defer cancel()
			clock, revision := f.store.clock, status(t, f.store).Revision
			f.store.clock = lapsing{clock, cancel}
			admission, identity := f.admission, f.participant
			identity.ParticipantID = "next"
			_, err = f.store.Admit(cancelled, revision, admission, identity)
			failCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
			f.store.clock = clock
			if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(before, after) || len(saved(f, "filler-1", "next")) != 1 {
				t.Fatal("a refused write changed the state", err)
			}
			// The one it would have removed is still saved and answers as such.
			revoke(t, f, "filler-1")
			failCode(t, admit(t, f, "filler-1"), "AUTHORITY_TASK_MISMATCH")
			if err := admit(t, f, "next"); err != nil || !slices.Equal(saved(f, "filler-1", "next"), []string{"next"}) {
				t.Fatal("the next write", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			run(t, f)
			if err := predecessorAcceptsState(f.root, testBinding); err != nil {
				t.Fatal("predecessor refused", err)
			}
		})
	}
}

// A later release may leave a snapshot above the byte bound with few
// participants. There too a revocation and a renewal are written, and nothing
// is removed for them.
func TestNativeStoreAboveTheByteBoundRevokesAndRenews(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approval, admission := longApproval(f, f.approval.Generation, 32, func(int) int { return 1000 })
	if err := f.store.UpdateApproval(ctx, status(t, f.store).Revision, approval); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	const participants = 40
	s := f.store.current
	g, err := authority.Derive(*s.Approval, admission, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := range participants {
		p, err := authority.Create(*g, authority.ParticipantAdmission{ParticipantID: fmt.Sprintf("participant-%d", i), Role: authority.Main, MutationOwnership: authority.NoOwnership})
		if err != nil {
			t.Fatal(err)
		}
		s.Participants[p.ParticipantID] = retainedParticipant{Value: *p}
	}
	raw, err := json.Marshal(stateDocument(testBinding, s))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= maxStateBytes {
		t.Fatal("not above the byte bound", len(raw))
	}
	if err = os.WriteFile(filepath.Join(f.root, stateName), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal("larger snapshot refused", err)
	}
	t.Cleanup(func() { store.Close() })
	// Through revision numbers of one digit more than the snapshot's own.
	for i := range 10 {
		if err = store.RevokeParticipant(ctx, status(t, store).Revision, fmt.Sprintf("participant-%d", i)); err != nil {
			t.Fatal("revocation blocked above the byte bound", err)
		}
	}
	renewed := approval
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	if err = store.UpdateApproval(ctx, status(t, store).Revision, renewed); err != nil {
		t.Fatal("renewal blocked above the byte bound", err)
	}
	if len(store.current.Participants) != participants {
		t.Fatal("removed for a write that adds nothing", len(store.current.Participants))
	}
	admission.AuthorityID = "authority-next"
	member := f.participant
	member.ParticipantID = "next"
	if _, err = store.Admit(ctx, status(t, store).Revision, admission, member); err != nil || len(store.current.Participants) != 1 {
		t.Fatal("admission refused for members that are gone", err, len(store.current.Participants))
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// reopen ends the store's holder and opens the store for the next one.
func reopen(t *testing.T, f *stateFixture) {
	t.Helper()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	f.store = store
	t.Cleanup(func() { store.Close() })
}

// The owner's ChatGPT connects every day, far longer than the store has places:
// after a clean quit, which revokes, and after a force quit, which leaves the
// participant saved as live with no holder.
func TestNativeConnectorConnectsForMoreSessionsThanTheStoreHolds(t *testing.T) {
	for name, quits := range map[string]func(day int) bool{
		"clean quits":     func(int) bool { return true },
		"force quits":     func(int) bool { return false },
		"both":            func(day int) bool { return day%3 == 0 },
		"one holder only": nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			f.approval.ExpiresAt = f.clock.Now().Add(1000 * 24 * time.Hour)
			approve(t, f)
			ctx := context.Background()
			for day := range maxParticipants + 40 {
				if quits != nil {
					reopen(t, &f)
					f.clock.ms.Add((24 * time.Hour).Milliseconds())
				}
				r, err := NewConnectorJournal(f.store)
				if err != nil {
					t.Fatal(err)
				}
				input := connectorInput(f)
				input.Participant.ParticipantID = fmt.Sprintf("connector-%d", day)
				input.Admission.AuthorityID = fmt.Sprintf("authority-%d", day)
				input.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Minute)
				if _, err = r.PublishConnector(ctx, input); err != nil {
					t.Fatal("refused on day", day, err)
				}
				if quits == nil || quits(day) {
					if err = r.WithdrawConnector(ctx, input.Participant.ParticipantID); err != nil {
						t.Fatal(day, err)
					}
				}
			}
			if len(f.store.current.Participants) > maxParticipants {
				t.Fatal(len(f.store.current.Participants))
			}
			if err := predecessorAcceptsState(f.root, testBinding); err != nil {
				t.Fatal("predecessor refused", err)
			}
			reopen(t, &f)
		})
	}
}

// Making room keeps what this holder works with: what it admitted, and the
// earlier participant it delegated from or answered for again.
func TestNativeStoreMakingRoomKeepsWhatTheHolderWorksWith(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	reopen(t, &f)
	ctx, store := context.Background(), f.store
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-7", "participant-7"
	if _, err := store.Admit(ctx, status(t, store).Revision, admission, member); err != nil {
		t.Fatal("an identical admission is observed", err)
	}
	// This one passes the bound: the earlier holder's participants go.
	child := authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Agent, MutationOwnership: authority.NoOwnership}}
	if _, err := store.Delegate(ctx, status(t, store).Revision, "participant-3", child); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"participant-3", "participant-7", "child"} {
		if snapshot(t, store, id).Participant == nil {
			t.Fatal("removed a participant in use:", id)
		}
	}
	if len(store.current.Participants) != 3 {
		t.Fatal("participants left", len(store.current.Participants))
	}
	reopen(t, &f)
	if snapshot(t, f.store, "child").Participant == nil {
		t.Fatal("the saved lineage does not open")
	}
}

// currentHost is a host guard that never loses the connector.
type currentHost struct{}

func (currentHost) WithConnectorCurrent(_ context.Context, _ connector.Host, inspect func(bool) error) error {
	return inspect(true)
}

// publishedOwner is the real connector owner over this real journal, published.
func publishedOwner(t *testing.T, f stateFixture) *connectorsvc.Service {
	t.Helper()
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := connectorsvc.New(&sync.Mutex{}, r, currentHost{}, f.clock, connectorInput(f))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Publish(context.Background(), connectorsvc.PublishCommand{}); err != nil {
		t.Fatal(err)
	}
	return owner
}

// requireUnknownAtTheDesktop fails unless the desktop mapper passes err on, as
// it does for every outcome it may not report as refused or unavailable.
func requireUnknownAtTheDesktop(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("committed withdrawal reported a clean success")
	}
	outcome, passed := envelope.Result(struct{}{}, err)
	if outcome != nil || passed == nil || kernel.Of(passed) != kernel.Unknown {
		t.Fatalf("committed withdrawal is not unknown at the desktop: %+v %v", outcome, err)
	}
}

// The revocation is committed once RevokeParticipant answers, so a failed
// readback can only be unknown, and nothing withdraws a second time.
func TestNativeConnectorJournalReadbackFailureAfterRevocationIsUnknown(t *testing.T) {
	f := fixtureState(t)
	owner := publishedOwner(t, f)
	before := status(t, f.store).Revision
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commits := 0
	// The Store gate never reads ctx again once it holds the committed bytes, so
	// the cancel lands exactly between the revocation and the readback.
	f.store.disk.syncDirectory = func(fd int) error { commits++; cancel(); return unix.Fsync(fd) }
	_, err := owner.Withdraw(ctx, connectorsvc.WithdrawCommand{})
	requireUnknownAtTheDesktop(t, err)
	var first *authority.Failure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Retry != "never" {
		t.Fatal("missing publication code", err)
	}
	if !hasFailureCode(err, "WORKSPACE_REQUEST_CANCELLED") {
		t.Fatal("readback cause is no longer reachable", err)
	}
	if _, err = owner.Withdraw(context.Background(), connectorsvc.WithdrawCommand{}); err == nil || commits != 1 {
		t.Fatal("withdrawal was repeated", err, commits)
	}
	if status(t, f.store).Revision != before+1 || snapshot(t, f.store, f.participant.ParticipantID).Participant != nil {
		t.Fatal("revocation was not committed")
	}
}

// Up to the revocation nothing changed, so its refusal stays a refusal.
func TestNativeConnectorJournalRefusalBeforeRevocationStaysRefused(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, f.store).Revision
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, got := range map[string]struct {
		err  error
		code string
	}{
		"cancelled": {r.WithdrawConnector(cancelled, "main"), "WORKSPACE_REQUEST_CANCELLED"},
		"absent":    {r.WithdrawConnector(context.Background(), "never-published"), "COMPUTER_PARTICIPANT_NOT_FOUND"},
	} {
		if kernel.Of(got.err) != kernel.Refused || !hasFailureCode(got.err, got.code) ||
			hasFailureCode(got.err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
			t.Fatal(name, got.err)
		}
	}
	if status(t, f.store).Revision != before {
		t.Fatal("a refused withdrawal wrote")
	}
}

// RevokeParticipant can itself fail after its rename. The Store already calls
// that unknown, and its classification reaches the desktop unchanged.
func TestNativeConnectorJournalUnknownRevocationCommitStaysUnknown(t *testing.T) {
	f := fixtureState(t)
	owner := publishedOwner(t, f)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	_, err := owner.Withdraw(context.Background(), connectorsvc.WithdrawCommand{})
	requireUnknownAtTheDesktop(t, err)
	if !OutcomeUnknown(err) || hasFailureCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("the Store classification was replaced", err)
	}
}
