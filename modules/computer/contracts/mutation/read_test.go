package mutation

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestMutationContractReadCannotDispatchOrAcknowledge(t *testing.T) {
	c, _, store, native, r := contractFixture(t)
	out, err := c.Read(context.Background(), r)
	var failure *Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_MUTATION_OPERATION_NOT_FOUND" || native.calls != 0 || store.admit != 0 || store.save != 0 {
		t.Fatalf("%#v %v", out, err)
	}
	_, err = c.Execute(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	r.CallID = "read"
	out, err = c.Read(context.Background(), r)
	if err != nil || out.Phase != "completed" || out.CallID != "read" || native.calls != 1 || store.admit != 1 || store.save != 1 {
		t.Fatalf("%#v %v", out, err)
	}
}

func TestMutationContractRetainDropsPayloadAndReadRetainedMatchesRead(t *testing.T) {
	c, _, store, native, r := contractFixture(t)
	if _, err := c.Execute(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	kept, digest, err := c.Retain(r)
	if err != nil || len(digest) != 64 {
		t.Fatalf("%q %v", digest, err)
	}
	edit, ok := kept.Operation.(Edit)
	original := r.Operation.(Edit)
	if !ok || len(edit.Edits) != 0 || edit.RelativePath != original.RelativePath || edit.ExpectedSHA256 != original.ExpectedSHA256 || kept.CallID != r.CallID || kept.OperationID != r.OperationID {
		t.Fatalf("payload kept or correlation lost: %#v", kept)
	}
	if len(original.Edits) != 1 {
		t.Fatal("Retain changed the caller's request")
	}
	full, err := c.Read(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{digest, ""} {
		req := kept
		if d == "" {
			req = r
		}
		got, err := c.ReadRetained(context.Background(), req, d)
		if err != nil || got.Phase != full.Phase || got.Publication != full.Publication || !reflect.DeepEqual(got.Receipt, full.Receipt) {
			t.Fatalf("digest %q: %#v %v", d, got, err)
		}
	}
	if native.calls != 1 || store.admit != 1 || store.save != 1 {
		t.Fatal("retained read dispatched")
	}
	var failure *Failure
	if _, err := c.ReadRetained(context.Background(), kept, "bad"); !errors.As(err, &failure) || failure.Code != "COMPUTER_INVALID_REQUEST" {
		t.Fatalf("bad digest: %v", err)
	}
}
