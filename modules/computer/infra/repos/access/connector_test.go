package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	kernel "github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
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
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	laterReleaseSnapshot(t, f, maxParticipants)
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.RevokeParticipant(context.Background(), status(t, store).Revision, "participant-1"); err != nil {
		t.Fatal(err)
	}
	r, err := NewConnectorJournal(store)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, store).Revision
	out, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err == nil || out.OriginalPublished || status(t, store).Revision != before {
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

// Step one of the two-step bound release: this build READS a snapshot with
// more than 256 participants, as the release after it may write. After such a
// rollback, revocation and other writes that do not grow the count keep
// working and stay canonical; an admission that would grow it is refused with
// the existing classified refusal and leaves the bytes untouched.
func TestNativeStoreAboveTheWriteBoundRevokesButNeverGrows(t *testing.T) {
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
	_, err = store.Admit(context.Background(), status(t, store).Revision, f.admission, f.participant)
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(after, raw) || status(t, store).Revision != 9 {
		t.Fatal("refused admission changed the snapshot", err)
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
}

// At the write bound, this build's own writes stay readable by 0.5.24 and the
// 257th participant is refused before publication.
func TestNativeStoreRefusesThe257thParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	laterReleaseSnapshot(t, f, maxParticipants)
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.RevokeParticipant(context.Background(), status(t, store).Revision, "participant-1"); err != nil {
		t.Fatal("write at the bound", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused this build's write", err)
	}
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Admit(context.Background(), status(t, store).Revision, f.admission, f.participant)
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(after, written) {
		t.Fatal("257th participant written", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// currentHost is a host guard that never loses the connector.
type currentHost struct{}

func (currentHost) WithConnectorCurrent(_ context.Context, _ repo.ConnectorHost, inspect func(bool) error) error {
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
	outcome, passed := desktop.Result(struct{}{}, err)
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
