package mutation

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func TestMutationReadMissingAndPreparedNeverAdmit(t *testing.T) {
	f := newExecutionFixture(t)
	_, err := f.service.Read(context.Background(), f.request)
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_NOT_FOUND")
	prepared, err := mutation.NewPrepared(bindingFor(f.request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	out, err := f.service.Read(context.Background(), f.request)
	if err != nil || out.Phase != "outcome_unknown" || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatalf("%#v %v", out, err)
	}
}
func TestMutationReadRetainedResultUnderNewSelectedTurn(t *testing.T) {
	f := newExecutionFixture(t)
	_, err := f.service.Execute(context.Background(), f.request)
	if err != nil {
		t.Fatal(err)
	}
	f.lease.binding.TurnID = "new-turn"
	f.request.TurnID = "new-turn"
	f.request.CallID = "read-call"
	f.request.Generation = 100
	reader, err := NewForExecution("op", f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	out, err := reader.Read(context.Background(), f.request)
	if err != nil || out.Phase != "completed" || out.TurnID != "new-turn" || out.Generation != 100 || f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatalf("%#v %v", out, err)
	}
	f.lease.a.Generation++
	out, err = reader.Read(context.Background(), f.request)
	if err == nil || out != nil {
		t.Fatal("disclosed after generation change")
	}
}

func TestMutationReadPreparedPeerCanLaterObserveTerminal(t *testing.T) {
	f := newExecutionFixture(t)
	prepared, err := mutation.NewPrepared(bindingFor(f.request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	out, err := f.service.Execute(context.Background(), f.request)
	if err != nil || out.Phase != "outcome_unknown" {
		t.Fatalf("%#v %v", out, err)
	}
	terminal, err := prepared.Complete(mutation.Receipt{Operation: mutation.WriteKind, RelativePath: "note.md", Bytes: 3, AfterSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulated first owner completion, not a retry/tombstone by this observer.
	f.store.record = terminal
	out, err = f.service.Read(context.Background(), f.request)
	if err != nil || out.Phase != "completed" || f.native.calls != 0 || f.store.saves != 0 || f.store.admissions != 1 {
		t.Fatalf("%#v %v", out, err)
	}
}

func TestMutationReadInvalidStoredStateIsUnavailable(t *testing.T) {
	f := newExecutionFixture(t)
	f.store.record = &mutation.State{}
	_, err := f.service.Read(context.Background(), f.request)
	requireCode(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("invalid state caused effect")
	}
}

// ReadDigest runs every check Read runs and differs only in taking the payload
// digest from the caller: same disclosure, same refusals after authority loss,
// and a wrong digest never reads another operation's record.
func TestMutationReadDigestSharesReadAuthorityAndDisclosure(t *testing.T) {
	f := newExecutionFixture(t)
	if _, err := f.service.Execute(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
	computed, err := f.service.Digest(context.Background(), DigestQuery{Request: f.request})
	if err != nil {
		t.Fatal(err)
	}
	digest := computed.Digest
	stripped := f.request
	write, ok := stripped.Operation.(Write)
	if !ok {
		t.Fatal("fixture request is not a write")
	}
	stripped.Operation = Write{RelativePath: write.RelativePath, ExpectedSHA256: write.ExpectedSHA256}
	full, err := f.service.Read(context.Background(), f.request)
	if err != nil {
		t.Fatal(err)
	}
	readDigest := func(s *Service, r ReadRequest, digest string) (*ReadResponse, error) {
		out, err := s.ReadDigest(context.Background(), ReadDigestQuery{Request: r, Digest: digest})
		if err != nil {
			return nil, err
		}
		return out.Response, nil
	}
	got, err := readDigest(f.service, stripped, digest)
	if err != nil || got.Phase != full.Phase || got.Publication != full.Publication || got.CallID != full.CallID || got.Receipt == nil || *got.Receipt != *full.Receipt {
		t.Fatalf("%#v %v", got, err)
	}
	if f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatal("digest read dispatched")
	}
	_, err = readDigest(f.service, stripped, "bad")
	requireCode(t, err, "COMPUTER_INVALID_REQUEST")
	other := make([]byte, len(digest))
	for i := range other {
		other[i] = 'b'
	}
	_, err = readDigest(f.service, stripped, string(other))
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	for _, loss := range []string{"expiry", "generation"} {
		g := newExecutionFixture(t)
		if _, err := g.service.Execute(context.Background(), g.request); err != nil {
			t.Fatal(err)
		}
		computed, err := g.service.Digest(context.Background(), DigestQuery{Request: g.request})
		if err != nil {
			t.Fatal(err)
		}
		d := computed.Digest
		s := g.request
		w := s.Operation.(Write)
		s.Operation = Write{RelativePath: w.RelativePath, ExpectedSHA256: w.ExpectedSHA256}
		switch loss {
		case "expiry":
			g.clock.now = g.lease.deadline
		case "generation":
			g.lease.a.Generation++
		}
		_, wantErr := g.service.Read(context.Background(), g.request)
		_, gotErr := readDigest(g.service, s, d)
		if wantErr == nil || gotErr == nil || gotErr.Error() != wantErr.Error() {
			t.Fatalf("%s: Read=%v ReadDigest=%v", loss, wantErr, gotErr)
		}
	}
}
